package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limits shared by all requests (docs/rate-limit-design.md 5.5, 5.6 and 6): the short-term rate,
// the number of requests using OpenAI at once, the quota of the day and the month, and the optional per-IP limits.

// jst is fixed, so that the day does not depend on the container's timezone or tzdata.
var jst = time.FixedZone("JST", 9*60*60)

const (
	rateLimitRetryAfterSecs = 5
	busyRetryAfterSecs      = 1
	ipHourlyRetryAfterSecs  = 60

	// ipStateTTL is longer than the hourly limit, so that a limit is never reset by forgetting it.
	ipStateTTL = 2 * time.Hour
	// ipSweepInterval is the shortest time between two sweeps of the expired per-IP states.
	ipSweepInterval = time.Minute
)

// ─── settings ────────────────────────────────────────────────────────────────

// limitSettings holds the limits. Every value can be changed with an environment variable
// (docs/rate-limit-design.md 5.12); docker-compose.yml lists them with the same defaults.
type limitSettings struct {
	ratePerMinute int
	rateBurst     int
	concurrency   int

	dailyUnits   int
	monthlyUnits int
	quotaFile    string

	trustProxyIP   bool
	trustedProxies []netip.Prefix
	ipPerMinute    int
	ipPerHour      int
	ipMaxKeys      int
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// loadLimitSettings reads the settings. A value that is not usable is an error, so that a typo
// stops the server from starting instead of silently removing a limit.
func loadLimitSettings() (limitSettings, error) {
	var s limitSettings
	for _, v := range []struct {
		name string
		def  int
		dst  *int
	}{
		{"RATE_LIMIT_PER_MINUTE", 20, &s.ratePerMinute},
		{"RATE_LIMIT_BURST", 20, &s.rateBurst},
		{"MAX_CONCURRENT_REQUESTS", 4, &s.concurrency},
		{"DAILY_QUOTA_UNITS", 400, &s.dailyUnits},
		{"MONTHLY_QUOTA_UNITS", 3000, &s.monthlyUnits},
		{"IP_RATE_LIMIT_PER_MINUTE", 10, &s.ipPerMinute},
		{"IP_RATE_LIMIT_PER_HOUR", 60, &s.ipPerHour},
		{"IP_RATE_LIMIT_MAX_KEYS", 10000, &s.ipMaxKeys},
	} {
		n, err := strconv.Atoi(envOr(v.name, strconv.Itoa(v.def)))
		if err != nil || n < 1 {
			return limitSettings{}, fmt.Errorf("%s must be a whole number of 1 or more", v.name)
		}
		*v.dst = n
	}
	s.quotaFile = envOr("QUOTA_FILE", "/data/quota.json")

	switch envOr("TRUST_PROXY_IP_HEADER", "false") {
	case "true":
		s.trustProxyIP = true
	case "false":
	default:
		return limitSettings{}, errors.New("TRUST_PROXY_IP_HEADER must be true or false")
	}
	for _, c := range strings.Split(os.Getenv("TRUSTED_PROXY_CIDRS"), ",") {
		if c = strings.TrimSpace(c); c == "" {
			continue
		}
		p, err := netip.ParsePrefix(c)
		if err != nil {
			return limitSettings{}, errors.New("TRUSTED_PROXY_CIDRS must be CIDRs separated by commas")
		}
		s.trustedProxies = append(s.trustedProxies, p)
	}
	if s.trustProxyIP && len(s.trustedProxies) == 0 {
		return limitSettings{}, errors.New("TRUSTED_PROXY_CIDRS is required when TRUST_PROXY_IP_HEADER is true")
	}
	return s, nil
}

// ─── quota of the day and the month ──────────────────────────────────────────

// quotaError is returned when the quota does not allow an OpenAI call.
type quotaError struct {
	state   bool // the quota file cannot be used (fail closed), not used up
	monthly bool // the quota of the month, not of the day, is used up
	used    int
	limit   int
}

func (e *quotaError) Error() string {
	switch {
	case e.state:
		return "quota state error"
	case e.monthly:
		return fmt.Sprintf("monthly quota reached (used=%d limit=%d)", e.used, e.limit)
	default:
		return fmt.Sprintf("daily quota reached (used=%d limit=%d)", e.used, e.limit)
	}
}

// quotaState is what was used, in nanodollars, so that small calls are added as they cost. months
// has the current month and, near its end, the next one.
type quotaState struct {
	date   string
	used   int64
	months map[string]int64
}

// quotaRecord is the saved form of quotaState. Used and Months are whole units, rounded up, as in
// the versions that counted only those: this version reads their file, and they read this one after
// a rollback. UsedNano and MonthsNano add the exact values.
type quotaRecord struct {
	Date       string           `json:"date"`
	Used       int              `json:"used"`
	Months     map[string]int   `json:"months"`
	UsedNano   int64            `json:"used_nano"`
	MonthsNano map[string]int64 `json:"months_nano"`
}

// maxSavedUnits is far above any real use, and small enough to be counted in nanodollars.
const maxSavedUnits = 1_000_000_000

// quota counts the units used today (JST) and this month (UTC, as OpenAI's monthly budget does),
// and keeps them in a file, so that a restart does not reset them.
type quota struct {
	mu         sync.Mutex
	path       string
	dailyLimit int
	monthLimit int
	now        func() time.Time
	state      quotaState
	broken     bool
}

const monthFormat = "2006-01"

// monthEndMargin is how long before the end of a month a call also counts for the next month,
// because it is not certain which of the two its cost belongs to. It is far longer than the
// longest call (interpretDeadline).
const monthEndMargin = 10 * time.Minute

func quotaDate(t time.Time) string { return t.In(jst).Format(time.DateOnly) }

// quotaMonths returns the months a call started at t counts for.
func quotaMonths(t time.Time) []string {
	months := []string{t.UTC().Format(monthFormat)}
	if next := t.Add(monthEndMargin).UTC().Format(monthFormat); next != months[0] {
		months = append(months, next)
	}
	return months
}

func (s quotaState) record() quotaRecord {
	r := quotaRecord{Date: s.date, Used: unitsFor(s.used), Months: map[string]int{}, UsedNano: s.used, MonthsNano: s.months}
	for m, nano := range s.months {
		r.Months[m] = unitsFor(nano)
	}
	return r
}

// state returns ok=false for a record that cannot be used.
func (r quotaRecord) state() (s quotaState, ok bool) {
	if _, err := time.Parse(time.DateOnly, r.Date); err != nil || r.Used < 0 || r.Used > maxSavedUnits || len(r.Months) == 0 {
		return quotaState{}, false
	}
	s = quotaState{date: r.Date, used: savedNano(r.Used, r.UsedNano), months: map[string]int64{}}
	for m, used := range r.Months {
		if _, err := time.Parse(monthFormat, m); err != nil || used < 0 || used > maxSavedUnits {
			return quotaState{}, false
		}
		s.months[m] = savedNano(used, r.MonthsNano[m])
	}
	return s, true
}

// savedNano returns the exact value only when it belongs to the units saved with it. Otherwise (a
// file of an earlier version, or units changed by hand) the units count, so nothing used is lost.
func savedNano(units int, nano int64) int64 {
	if nano >= 0 && unitsFor(nano) == units {
		return nano
	}
	return int64(units) * nanoPerUnit
}

// newQuota reads the saved state. Only a file that does not exist starts from 0; one that cannot
// be read or is malformed stops every OpenAI call until it is repaired (fail closed).
func newQuota(path string, dailyLimit, monthLimit int, now func() time.Time) *quota {
	q := &quota{path: path, dailyLimit: dailyLimit, monthLimit: monthLimit, now: now}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return q
	}
	var saved quotaRecord
	if err == nil {
		err = json.Unmarshal(b, &saved)
	}
	ok := false
	if err == nil {
		q.state, ok = saved.state()
	}
	if !ok {
		log.Printf("limit: limit_type=quota_state_error: the quota file cannot be used; OpenAI calls are stopped until it is repaired or removed and the server is restarted")
		q.broken = true
	}
	return q
}

// reservation is the most one OpenAI call can cost, taken from the quota before the call.
// Without a call to settle they stay used: the call may have reached OpenAI.
type reservation struct {
	q      *quota
	nano   int64
	date   string
	months []string
}

// reserve takes units from the quota of today and of this month, both or neither, and saves the
// result before the caller calls OpenAI.
func (q *quota) reserve(units int) (*reservation, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.broken {
		return nil, &quotaError{state: true}
	}
	now := q.now()
	r := &reservation{q: q, nano: int64(units) * nanoPerUnit, date: quotaDate(now), months: quotaMonths(now)}
	next := quotaState{date: r.date, months: map[string]int64{}}
	if q.state.date == r.date {
		next.used = q.state.used
	}
	// The limits are whole units, so a sum is over one exactly when it is over it rounded up.
	for _, m := range r.months {
		used := q.state.months[m]
		if unitsFor(used+r.nano) > q.monthLimit {
			return nil, &quotaError{monthly: true, used: unitsFor(used), limit: q.monthLimit}
		}
		next.months[m] = used + r.nano
	}
	if unitsFor(next.used+r.nano) > q.dailyLimit {
		return nil, &quotaError{used: unitsFor(next.used), limit: q.dailyLimit}
	}
	next.used += r.nano
	if err := q.save(next); err != nil {
		// OpenAI is not called, so the units in memory stay as they were.
		return nil, &quotaError{state: true}
	}
	q.state = next
	used, monthUsed := unitsFor(next.used), unitsFor(next.months[r.months[0]])
	log.Printf("quota: units=%d used=%d remaining=%d month_used=%d month_remaining=%d",
		units, used, q.dailyLimit-used, monthUsed, q.monthLimit-monthUsed)
	return r, nil
}

// settle replaces the reservation with the cost reported by OpenAI, without rounding it. With err
// (no usable usage) the reservation stays as it is. A day or month that has already ended is left
// alone.
func (r *reservation) settle(nano int64, err error) {
	if r == nil || err != nil {
		return
	}
	q := r.q
	q.mu.Lock()
	defer q.mu.Unlock()
	diff := nano - r.nano
	r.nano = nano // a second call changes nothing
	if diff == 0 {
		return
	}
	if diff > 0 {
		log.Printf("WARN: quota: a call used %.3f units more than it reserved", float64(diff)/nanoPerUnit)
	}
	next := quotaState{date: q.state.date, used: q.state.used, months: maps.Clone(q.state.months)}
	if next.date == r.date {
		next.used += diff
	}
	for _, m := range r.months {
		if _, ok := next.months[m]; ok {
			next.months[m] += diff
		}
	}
	if err := q.save(next); err != nil {
		// The units stay reserved, in memory as in the file.
		log.Printf("WARN: quota: the unused units could not be returned")
		return
	}
	q.state = next
	log.Printf("quota: settled units=%.3f used=%d", float64(nano)/nanoPerUnit, unitsFor(next.used))
}

// save replaces the file with a rename, so that a crash never leaves a half-written one.
func (q *quota) save(s quotaState) error {
	b, err := json.Marshal(s.record())
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(q.path), ".quota-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly after the rename
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), q.path)
}

// secondsToNextDay returns the seconds until the next midnight in JST.
func secondsToNextDay(now time.Time) int {
	t := now.In(jst)
	next := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, jst)
	return int((next.Sub(t) + time.Second - 1) / time.Second)
}

// secondsToNextMonth returns the seconds until the next month in UTC.
func secondsToNextMonth(now time.Time) int {
	t := now.UTC()
	next := time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	return int((next.Sub(t) + time.Second - 1) / time.Second)
}

// ─── per-IP limits ───────────────────────────────────────────────────────────

type ipState struct {
	minute   *rate.Limiter
	hour     *rate.Limiter
	lastSeen time.Time
}

type ipLimiter struct {
	mu        sync.Mutex
	perMinute int
	perHour   int
	maxKeys   int
	now       func() time.Time
	states    map[netip.Addr]*ipState
	lastSweep time.Time
	overflow  *rate.Limiter
}

func perMinuteLimiter(n, burst int) *rate.Limiter {
	return rate.NewLimiter(rate.Limit(float64(n)/60), burst)
}

func newIPLimiter(s limitSettings, now func() time.Time) *ipLimiter {
	return &ipLimiter{
		perMinute: s.ipPerMinute, perHour: s.ipPerHour, maxKeys: s.ipMaxKeys, now: now,
		states:   map[netip.Addr]*ipState{},
		overflow: perMinuteLimiter(s.ipPerMinute, s.ipPerMinute),
	}
}

// ipKey normalizes an address: IPv4-mapped IPv6 to IPv4, and IPv6 to its /64.
func ipKey(a netip.Addr) netip.Addr {
	a = a.Unmap().WithZone("")
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.Addr()
	}
	return a
}

// allow takes one request from the limits of addr and returns the limit_type that stopped it, or
// "" when it is allowed. When there are too many addresses, new ones share one limit.
func (l *ipLimiter) allow(addr netip.Addr) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now, key := l.now(), ipKey(addr)
	st, ok := l.states[key]
	if !ok {
		if len(l.states) >= l.maxKeys && now.Sub(l.lastSweep) >= ipSweepInterval {
			l.lastSweep = now
			for k, s := range l.states {
				if now.Sub(s.lastSeen) > ipStateTTL {
					delete(l.states, k)
				}
			}
		}
		if len(l.states) >= l.maxKeys {
			if !l.overflow.AllowN(now, 1) {
				return "ip_overflow"
			}
			return ""
		}
		st = &ipState{
			minute: perMinuteLimiter(l.perMinute, l.perMinute),
			hour:   rate.NewLimiter(rate.Limit(float64(l.perHour)/3600), l.perHour),
		}
		l.states[key] = st
	}
	st.lastSeen = now
	if !st.minute.AllowN(now, 1) {
		return "ip_rate"
	}
	if !st.hour.AllowN(now, 1) {
		return "ip_hourly"
	}
	return ""
}

// ─── limiter ─────────────────────────────────────────────────────────────────

// limiter applies the shared limits to the endpoints that use OpenAI.
type limiter struct {
	settings limitSettings
	now      func() time.Time
	global   *rate.Limiter
	slots    chan struct{}
	quota    *quota
	ips      *ipLimiter // nil unless TRUST_PROXY_IP_HEADER is true
}

func newLimiter(s limitSettings, now func() time.Time) *limiter {
	l := &limiter{
		settings: s,
		now:      now,
		global:   perMinuteLimiter(s.ratePerMinute, s.rateBurst),
		slots:    make(chan struct{}, s.concurrency),
		quota:    newQuota(s.quotaFile, s.dailyUnits, s.monthlyUnits, now),
	}
	if s.trustProxyIP {
		l.ips = newIPLimiter(s, now)
	}
	return l
}

type limiterKey struct{}

// limiterFrom returns the limiter set by guard, or nil when a handler is called without it (tests).
func limiterFrom(ctx context.Context) *limiter {
	l, _ := ctx.Value(limiterKey{}).(*limiter)
	return l
}

func writeRetryable(w http.ResponseWriter, status int, code, msg string, retryAfterSecs int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSecs))
	writeError(w, status, code, msg)
}

// clientIP returns X-Real-IP when the request comes from a trusted proxy.
func (l *limiter) clientIP(r *http.Request) (netip.Addr, bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	trusted := false
	for _, p := range l.settings.trustedProxies {
		trusted = trusted || p.Contains(peer.Addr().Unmap())
	}
	values := r.Header.Values("X-Real-IP")
	if !trusted || len(values) != 1 {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(values[0]))
	return addr, err == nil
}

// guard checks the per-IP and short-term limits before h reads the body, and passes the limiter
// to h for startOpenAIWork and beginOpenAICall.
func (l *limiter) guard(endpoint string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if l.ips != nil {
			addr, ok := l.clientIP(r)
			if !ok {
				logLimit(endpoint, "untrusted_proxy", http.StatusForbidden)
				writeError(w, http.StatusForbidden, codeForbidden, "forbidden")
				return
			}
			if limitType := l.ips.allow(addr); limitType != "" {
				retryAfter := rateLimitRetryAfterSecs
				if limitType == "ip_hourly" {
					retryAfter = ipHourlyRetryAfterSecs
				}
				logLimit(endpoint, limitType, http.StatusTooManyRequests)
				writeRetryable(w, http.StatusTooManyRequests, codeRateLimited, "too many requests", retryAfter)
				return
			}
		}
		if !l.global.AllowN(l.now(), 1) {
			logLimit(endpoint, "global_rate", http.StatusTooManyRequests)
			writeRetryable(w, http.StatusTooManyRequests, codeRateLimited, "too many requests", rateLimitRetryAfterSecs)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), limiterKey{}, l)))
	}
}

// startOpenAIWork takes one of the slots for requests using OpenAI. Handlers call it after the
// input is checked and keep the slot until they return, so a slow upload never holds one. When
// all slots are taken it writes 503 busy and returns ok=false.
func startOpenAIWork(w http.ResponseWriter, ctx context.Context, endpoint string) (release func(), ok bool) {
	l := limiterFrom(ctx)
	if l == nil {
		return func() {}, true
	}
	select {
	case l.slots <- struct{}{}:
		return func() { <-l.slots }, true
	default:
		logLimit(endpoint, "busy", http.StatusServiceUnavailable)
		writeRetryable(w, http.StatusServiceUnavailable, codeBusy, "busy", busyRetryAfterSecs)
		return nil, false
	}
}

// writeQuotaError writes the response for a call stopped by the quota.
func writeQuotaError(w http.ResponseWriter, ctx context.Context, endpoint string, e *quotaError) {
	if e.state {
		logLimit(endpoint, "quota_state_error", http.StatusServiceUnavailable)
		writeError(w, http.StatusServiceUnavailable, codeServiceUnavailable, "service unavailable")
		return
	}
	now := time.Now()
	if l := limiterFrom(ctx); l != nil {
		now = l.now()
	}
	limitType, code, msg, retryAfter := "daily", codeDailyLimitReached, "daily limit reached", secondsToNextDay(now)
	if e.monthly {
		limitType, code, msg, retryAfter = "monthly", codeMonthlyLimitReached, "monthly limit reached", secondsToNextMonth(now)
	}
	log.Printf("limit: endpoint=%s limit_type=%s status=%d used=%d remaining=%d",
		endpoint, limitType, http.StatusTooManyRequests, e.used, e.limit-e.used)
	writeRetryable(w, http.StatusTooManyRequests, code, msg, retryAfter)
}
