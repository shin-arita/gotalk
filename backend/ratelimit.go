package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"
)

// Limits shared by all requests (docs/rate-limit-design.md 5.5, 5.6 and 6): the short-term rate,
// the number of requests using OpenAI at once, the daily quota, and the optional per-IP limits.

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

	dailyUnits         int
	quotaFile          string
	responsesUnits     int
	photoUnits         int
	transcriptionUnits int
	ttsRunesPerUnit    int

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
		{"RATE_LIMIT_BURST", 10, &s.rateBurst},
		{"MAX_CONCURRENT_REQUESTS", 4, &s.concurrency},
		{"DAILY_QUOTA_UNITS", 400, &s.dailyUnits},
		{"QUOTA_UNITS_RESPONSES", 1, &s.responsesUnits},
		{"QUOTA_UNITS_PHOTO", 3, &s.photoUnits},
		{"QUOTA_UNITS_TRANSCRIPTION", 6, &s.transcriptionUnits},
		{"QUOTA_TTS_CHARS_PER_UNIT", 10, &s.ttsRunesPerUnit},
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

// ─── OpenAI call kinds and their quota units ─────────────────────────────────

type openAICallKind int

const (
	kindResponses openAICallKind = iota
	kindPhoto
	kindTranscription
	kindTTS
)

// openAICall describes one paid call for the daily quota. runes is used only by kindTTS.
type openAICall struct {
	kind  openAICallKind
	runes int
}

var (
	responsesCall     = openAICall{kind: kindResponses}
	photoCall         = openAICall{kind: kindPhoto}
	transcriptionCall = openAICall{kind: kindTranscription}
)

func ttsCall(text string) openAICall {
	return openAICall{kind: kindTTS, runes: utf8.RuneCountInString(text)}
}

// units returns the quota units of one call. One unit is about $0.001, rounded up:
//   - Responses (gpt-6-luna, $0.10 in / $0.50 out per 1M tokens, at most 1,024 output tokens)
//   - photo (the same model with an image and at most 4,096 output tokens)
//   - transcription (gpt-transcribe, $0.0045 per minute)
//   - TTS (gpt-realtime-2.1-mini, $20 per 1M audio tokens at 50 ms each = $0.0004 per second),
//     by the length of the text: 10 characters take at most about 2.5 seconds.
func (s limitSettings) units(c openAICall) int {
	switch c.kind {
	case kindPhoto:
		return s.photoUnits
	case kindTranscription:
		return s.transcriptionUnits
	case kindTTS:
		return 1 + (c.runes+s.ttsRunesPerUnit-1)/s.ttsRunesPerUnit
	default:
		return s.responsesUnits
	}
}

// ─── daily quota ─────────────────────────────────────────────────────────────

// quotaError is returned when the daily quota does not allow an OpenAI call.
type quotaError struct {
	state bool // the quota file cannot be used (fail closed), not used up
	used  int
	limit int
}

func (e *quotaError) Error() string {
	if e.state {
		return "daily quota state error"
	}
	return fmt.Sprintf("daily quota reached (used=%d limit=%d)", e.used, e.limit)
}

type quotaState struct {
	Date string `json:"date"`
	Used int    `json:"used"`
}

// dailyQuota counts the units used today (JST) and keeps them in a file, so that a restart does
// not reset them.
type dailyQuota struct {
	mu     sync.Mutex
	path   string
	limit  int
	now    func() time.Time
	state  quotaState
	broken bool
}

func quotaDate(t time.Time) string { return t.In(jst).Format(time.DateOnly) }

// newDailyQuota reads the saved state. Only a file that does not exist starts from 0; one that
// cannot be read or is malformed stops every OpenAI call until it is repaired (fail closed).
func newDailyQuota(path string, limit int, now func() time.Time) *dailyQuota {
	q := &dailyQuota{path: path, limit: limit, now: now, state: quotaState{Date: quotaDate(now())}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return q
	}
	var s quotaState
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err == nil {
		_, err = time.Parse(time.DateOnly, s.Date)
	}
	if err != nil || s.Used < 0 {
		log.Printf("limit: limit_type=quota_state_error: the quota file cannot be used; OpenAI calls are stopped until it is repaired or removed and the server is restarted")
		q.broken = true
		return q
	}
	q.state = s
	return q
}

// consume takes units from today's quota and saves the result before the caller calls OpenAI.
// The units are not returned when the call fails later, because it may have reached OpenAI.
func (q *dailyQuota) consume(units int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.broken {
		return &quotaError{state: true}
	}
	next := q.state
	if today := quotaDate(q.now()); next.Date != today {
		next = quotaState{Date: today}
	}
	if next.Used+units > q.limit {
		return &quotaError{used: next.Used, limit: q.limit}
	}
	next.Used += units
	if err := q.save(next); err != nil {
		// OpenAI is not called, so the units in memory stay as they were.
		return &quotaError{state: true}
	}
	q.state = next
	log.Printf("quota: units=%d used=%d remaining=%d", units, next.Used, q.limit-next.Used)
	return nil
}

// save replaces the file with a rename, so that a crash never leaves a half-written one.
func (q *dailyQuota) save(s quotaState) error {
	b, err := json.Marshal(s)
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
	quota    *dailyQuota
	ips      *ipLimiter // nil unless TRUST_PROXY_IP_HEADER is true
}

func newLimiter(s limitSettings, now func() time.Time) *limiter {
	l := &limiter{
		settings: s,
		now:      now,
		global:   perMinuteLimiter(s.ratePerMinute, s.rateBurst),
		slots:    make(chan struct{}, s.concurrency),
		quota:    newDailyQuota(s.quotaFile, s.dailyUnits, now),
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

// writeQuotaError writes the response for a call stopped by the daily quota.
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
	log.Printf("limit: endpoint=%s limit_type=daily status=%d used=%d remaining=%d",
		endpoint, http.StatusTooManyRequests, e.used, e.limit-e.used)
	writeRetryable(w, http.StatusTooManyRequests, codeDailyLimitReached, "daily limit reached", secondsToNextDay(now))
}
