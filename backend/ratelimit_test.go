package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// testClock is a clock that tests move by hand.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// noon is 12:00 in JST.
func newTestClock() *testClock { return &testClock{t: time.Date(2027, 1, 10, 3, 0, 0, 0, time.UTC)} }

func testSettings(t *testing.T) limitSettings {
	t.Helper()
	t.Setenv("QUOTA_FILE", filepath.Join(t.TempDir(), "quota.json"))
	s, err := loadLimitSettings()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testLimiter(t *testing.T) *limiter { return newLimiter(testSettings(t), newTestClock().now) }

func savedQuota(t *testing.T, path string) quotaRecord {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s quotaRecord
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func translateReq() *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(translateBodyLangs("hello", enKo)))
}

var translateReplies = []string{openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ko","translatedText":"x"}`), openAITextResponse("y")}

// ─── settings ────────────────────────────────────────────────────────────────

func TestLoadLimitSettings(t *testing.T) {
	s := testSettings(t)
	if s.ratePerMinute != 20 || s.rateBurst != 20 || s.concurrency != 4 || s.dailyUnits != 400 || s.monthlyUnits != 3000 || s.trustProxyIP ||
		s.ipPerMinute != 10 || s.ipPerHour != 60 || s.ipMaxKeys != 10000 {
		t.Fatalf("defaults changed: %+v", s)
	}
	for _, tc := range [][2]string{
		{"DAILY_QUOTA_UNITS", "0"}, {"DAILY_QUOTA_UNITS", "-1"}, {"MONTHLY_QUOTA_UNITS", "0"}, {"RATE_LIMIT_BURST", "ten"}, {"MAX_CONCURRENT_REQUESTS", "1.5"},
		{"TRUST_PROXY_IP_HEADER", "yes"}, {"TRUST_PROXY_IP_HEADER", "true"}, {"TRUSTED_PROXY_CIDRS", "10.0.0.1"},
	} {
		t.Run(tc[0]+"="+tc[1], func(t *testing.T) {
			t.Setenv(tc[0], tc[1])
			if _, err := loadLimitSettings(); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// docker-compose.yml must list every setting with the same default as the code.
func TestComposeListsLimitSettings(t *testing.T) {
	b, err := os.ReadFile("../docker-compose.yml")
	if err != nil {
		t.Skip("docker-compose.yml is not available")
	}
	for name, def := range map[string]string{
		"RATE_LIMIT_PER_MINUTE": "20", "RATE_LIMIT_BURST": "20", "MAX_CONCURRENT_REQUESTS": "4", "DAILY_QUOTA_UNITS": "400",
		"MONTHLY_QUOTA_UNITS":      "3000",
		"IP_RATE_LIMIT_PER_MINUTE": "10", "IP_RATE_LIMIT_PER_HOUR": "60", "IP_RATE_LIMIT_MAX_KEYS": "10000",
		"TRUST_PROXY_IP_HEADER": "false", "TRUSTED_PROXY_CIDRS": "",
	} {
		if want := fmt.Sprintf("%s=${%s:-%s}", name, name, def); !strings.Contains(string(b), want) {
			t.Errorf("docker-compose.yml has no %q", want)
		}
	}
}

// ─── quota ─────────────────────────────────────────────────────────────

func TestQuota_PersistsAndResets(t *testing.T) {
	clock := newTestClock()
	path := filepath.Join(t.TempDir(), "quota.json")
	q := newQuota(path, 10, 1000, clock.now)
	if _, err := q.reserve(4); err != nil {
		t.Fatal(err)
	}
	if got := savedQuota(t, path); !reflect.DeepEqual(got, quotaRecord{"2027-01-10", 4, map[string]int{"2027-01": 4}, 4 * nanoPerUnit, map[string]int64{"2027-01": 4 * nanoPerUnit}}) {
		t.Fatalf("saved %+v", got)
	}

	// A restart goes on from the saved state.
	q = newQuota(path, 10, 1000, clock.now)
	if _, err := q.reserve(6); err != nil {
		t.Fatal(err)
	}
	var qe *quotaError
	if _, err := q.reserve(1); !errors.As(err, &qe) || qe.state || qe.used != 10 {
		t.Fatalf("err=%v", err)
	}

	// The day changes at midnight in JST (15:00 UTC), 12 hours after the start.
	clock.add(12*time.Hour - time.Second)
	if _, err := q.reserve(1); err == nil {
		t.Fatal("still the same day")
	}
	clock.add(time.Second)
	if _, err := q.reserve(1); err != nil {
		t.Fatal(err)
	}
	if got := savedQuota(t, path); !reflect.DeepEqual(got, quotaRecord{"2027-01-11", 1, map[string]int{"2027-01": 11}, 1 * nanoPerUnit, map[string]int64{"2027-01": 11 * nanoPerUnit}}) {
		t.Fatalf("saved %+v", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("temporary files are left: %v", entries)
	}
}

func TestQuota_FailClosed(t *testing.T) {
	clock := newTestClock()
	assertState := func(t *testing.T, q *quota) {
		t.Helper()
		var qe *quotaError
		if _, err := q.reserve(1); !errors.As(err, &qe) || !qe.state {
			t.Fatalf("err=%v want a state error", err)
		}
	}
	for name, content := range map[string]string{
		"empty": "", "not JSON": "x", "bad date": `{"date":"today","used":1}`, "no date": `{"used":1}`,
		"negative":        `{"date":"2027-01-10","used":-1,"months":{"2027-01":1}}`,
		"no months":       `{"date":"2027-01-10","used":1}`,
		"bad month":       `{"date":"2027-01-10","used":1,"months":{"January":1}}`,
		"negative month":  `{"date":"2027-01-10","used":1,"months":{"2027-01":-1}}`,
		"too large":       `{"date":"2027-01-10","used":9223372036854775807,"months":{"2027-01":1}}`,
		"too large month": `{"date":"2027-01-10","used":1,"months":{"2027-01":9223372036854775807}}`,
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			path := filepath.Join(t.TempDir(), "quota.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			assertState(t, newQuota(path, 10, 1000, clock.now))
			assertLogIncludes(t, logs.String(), "quota_state_error")
			if b, _ := os.ReadFile(path); string(b) != content {
				t.Error("the broken file must be left as it is")
			}
		})
	}
	t.Run("unreadable (a directory)", func(t *testing.T) { assertState(t, newQuota(t.TempDir(), 10, 1000, clock.now)) })
	t.Run("cannot be saved", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "data")
		q := newQuota(filepath.Join(dir, "quota.json"), 10, 1000, clock.now)
		assertState(t, q)
		// OpenAI was not called, so the units are still available once saving works again.
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := q.reserve(10); err != nil {
			t.Fatal(err)
		}
	})
}

func TestQuota_Concurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota.json")
	q := newQuota(path, 50, 1000, newTestClock().now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 100 {
		wg.Go(func() {
			if _, err := q.reserve(1); err == nil {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if allowed != 50 || savedQuota(t, path).Used != 50 {
		t.Fatalf("allowed=%d saved=%d want 50", allowed, savedQuota(t, path).Used)
	}
}

func TestQuota_Handlers(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")

	t.Run("each call is counted, and the limit is 429 until midnight", func(t *testing.T) {
		logs := captureLog(t)
		s := testSettings(t)
		s.dailyUnits = 3
		clock := newTestClock()
		mux := newMux(newLimiter(s, clock.now))
		newRecordingMock(t, translateReplies...)
		if rec := serve(mux, translateReq()); rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if got := savedQuota(t, s.quotaFile).Used; got != 2 {
			t.Fatalf("used=%d want 2 (translation and back-translation)", got)
		}
		// The next translation gets the last unit, and is stopped before the back-translation.
		m := newRecordingMock(t, translateReplies...)
		rec := serve(mux, translateReq())
		assertErrorCode(t, rec, http.StatusTooManyRequests, codeDailyLimitReached)
		if got := rec.Header().Get("Retry-After"); got != "43200" {
			t.Errorf("Retry-After=%q want 43200 (12 hours)", got)
		}
		if len(m.urls) != 1 {
			t.Errorf("calls=%d want 1", len(m.urls))
		}
		assertLogIncludes(t, logs.String(), "limit: endpoint=/api/translate limit_type=daily status=429 used=3 remaining=0")
		assertLogExcludes(t, logs.String(), "hello")
	})

	t.Run("a broken file is 503 without a call", func(t *testing.T) {
		logs := captureLog(t)
		s := testSettings(t)
		if err := os.WriteFile(s.quotaFile, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mux := newMux(newLimiter(s, newTestClock().now))
		failOnOpenAICall(t)
		assertErrorCode(t, serve(mux, translateReq()), http.StatusServiceUnavailable, codeServiceUnavailable)
		assertLogIncludes(t, logs.String(), "limit: endpoint=/api/translate limit_type=quota_state_error status=503")
	})

	t.Run("every endpoint", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			req  *http.Request
		}{
			{"translate", translateReq()},
			{"tts", httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"hello"}`))},
			{"interpret", buildInterpret(t, testRecording, map[string]string{"myLanguage": jaLang, "theirLanguage": enLang})},
			{"photo", buildPhoto(t, testImage(t, "jpeg"), "["+enLang+","+jaLang+"]")},
		} {
			s := testSettings(t)
			s.dailyUnits = 0
			mux := newMux(newLimiter(s, newTestClock().now))
			failOnOpenAICall(t)
			rec := serve(mux, tc.req)
			if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), codeDailyLimitReached) {
				t.Errorf("%s: status=%d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("invalid input uses no units", func(t *testing.T) {
		s := testSettings(t)
		mux := newMux(newLimiter(s, newTestClock().now))
		failOnOpenAICall(t)
		serve(mux, httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":""}`)))
		if _, err := os.Stat(s.quotaFile); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the quota was used: %v", err)
		}
	})

	t.Run("canceled before the call uses no units, failed calls keep them", func(t *testing.T) {
		s := testSettings(t)
		mux := newMux(newLimiter(s, newTestClock().now))
		failOnOpenAICall(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		serve(mux, translateReq().WithContext(ctx))
		if _, err := os.Stat(s.quotaFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the quota was used: %v", err)
		}
		setMockTransport(t, func(*http.Request) (*http.Response, error) { return nil, errors.New("network error") })
		serve(mux, translateReq())
		if got := savedQuota(t, s.quotaFile).Used; got != 1 {
			t.Errorf("used=%d want 1", got)
		}
	})
}

// The quota of the month follows UTC, and a call in its last 10 minutes counts for both months.
func TestQuota_Month(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota.json")
	clock := &testClock{t: time.Date(2027, 1, 31, 23, 49, 59, 0, time.UTC)}
	q := newQuota(path, 100, 20, clock.now)
	months := func() map[string]int { return savedQuota(t, path).Months }
	want := func(step string, m map[string]int) {
		t.Helper()
		if got := months(); !reflect.DeepEqual(got, m) {
			t.Fatalf("%s: months=%v want %v", step, got, m)
		}
	}
	mustReserve := func(units int) *reservation {
		t.Helper()
		r, err := q.reserve(units)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mustReserve(10)
	want("before the last 10 minutes", map[string]int{"2027-01": 10})
	clock.add(time.Second)
	mustReserve(5) // its result never becomes known
	r := mustReserve(4)
	want("in the last 10 minutes", map[string]int{"2027-01": 19, "2027-02": 9})

	// Either month can stop a call, and then nothing is taken from the other.
	var qe *quotaError
	if _, err := q.reserve(2); !errors.As(err, &qe) || !qe.monthly || qe.used != 19 {
		t.Fatalf("err=%v", err)
	}
	want("after a refusal", map[string]int{"2027-01": 19, "2027-02": 9})

	r.settle(1*nanoPerUnit, nil)
	want("settled in both months", map[string]int{"2027-01": 16, "2027-02": 6})

	last := mustReserve(4)
	clock.add(10 * time.Minute)
	mustReserve(1)
	want("next month", map[string]int{"2027-02": 11})
	last.settle(1*nanoPerUnit, nil)
	want("settled after the month ended", map[string]int{"2027-02": 8})
	if _, err := q.reserve(13); !errors.As(err, &qe) || !qe.monthly {
		t.Fatalf("err=%v", err)
	}
}

func TestQuota_Settle(t *testing.T) {
	clock := newTestClock()
	path := filepath.Join(t.TempDir(), "quota.json")
	q := newQuota(path, 100, 100, clock.now)
	check := func(step string, want int) {
		t.Helper()
		s := savedQuota(t, path)
		if s.Used != want || s.Months["2027-01"] != want {
			t.Fatalf("%s: saved %+v want %d", step, s, want)
		}
	}
	r, _ := q.reserve(10)
	r.settle(2*nanoPerUnit+1, nil)
	check("the saved units are rounded up", 3)
	r.settle(2*nanoPerUnit+1, nil)
	check("settled twice", 3)
	r, _ = q.reserve(10)
	r.settle(0, errNoUsage)
	check("no usage keeps the reservation, and only the sum is rounded", 13)
	r, _ = q.reserve(1)
	r.settle(3*nanoPerUnit, nil)
	check("more than reserved is counted", 16)

	// A reservation left by a crash stays used after the restart.
	if _, err := q.reserve(4); err != nil {
		t.Fatal(err)
	}
	q = newQuota(path, 100, 100, clock.now)
	if _, err := q.reserve(1); err != nil {
		t.Fatal(err)
	}
	check("after a restart", 21)

	// A new day: units of yesterday's call go back to the month only.
	r, _ = q.reserve(10)
	clock.add(24 * time.Hour)
	if _, err := q.reserve(1); err != nil {
		t.Fatal(err)
	}
	r.settle(1*nanoPerUnit, nil)
	if s := savedQuota(t, path); s.Used != 1 || s.Months["2027-01"] != 23 {
		t.Fatalf("saved %+v", s)
	}
}

// Small costs are added as they are. Rounding each call up counted them as up to 1 unit each.
func TestQuota_AddsFractions(t *testing.T) {
	clock := newTestClock()
	path := filepath.Join(t.TempDir(), "quota.json")
	q := newQuota(path, 2, 1000, clock.now)
	for i := range 20 {
		if i%5 == 0 {
			q = newQuota(path, 2, 1000, clock.now) // a restart keeps the fraction
		}
		r, err := q.reserve(1)
		if err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
		r.settle(nanoPerUnit/20, nil)
	}
	if got := savedQuota(t, path); got.UsedNano != nanoPerUnit || got.Used != 1 || got.Months["2027-01"] != 1 {
		t.Fatalf("saved %+v want exactly 1 unit", got)
	}
	// The limit still holds for what a call could cost, not only for what was used.
	r, err := q.reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	r.settle(1, nil)
	var qe *quotaError
	if _, err := q.reserve(1); !errors.As(err, &qe) || qe.used != 2 {
		t.Fatalf("err=%v", err)
	}
}

// The file of an earlier version has only whole units. They go on as they are.
func TestQuota_SavedUnits(t *testing.T) {
	for name, tc := range map[string]struct {
		content  string
		day, jan int64
	}{
		"earlier version":  {`{"date":"2027-01-10","used":7,"months":{"2027-01":20}}`, 7 * nanoPerUnit, 20 * nanoPerUnit},
		"this version":     {`{"date":"2027-01-10","used":7,"months":{"2027-01":20},"used_nano":6000001,"months_nano":{"2027-01":19500000}}`, 6_000_001, 19_500_000},
		"changed by hand":  {`{"date":"2027-01-10","used":9,"months":{"2027-01":30},"used_nano":6000001,"months_nano":{"2027-01":19500000}}`, 9 * nanoPerUnit, 30 * nanoPerUnit},
		"negative exact":   {`{"date":"2027-01-10","used":0,"months":{"2027-01":0},"used_nano":-5,"months_nano":{"2027-01":-5}}`, 0, 0},
		"no exact a month": {`{"date":"2027-01-10","used":7,"months":{"2027-01":20},"used_nano":6500000}`, 6_500_000, 20 * nanoPerUnit},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "quota.json")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := newQuota(path, 100, 100, newTestClock().now).reserve(1); err != nil {
				t.Fatal(err)
			}
			got := savedQuota(t, path)
			if got.UsedNano != tc.day+nanoPerUnit || got.MonthsNano["2027-01"] != tc.jan+nanoPerUnit {
				t.Errorf("saved %+v want %d and %d more than one unit", got, tc.day, tc.jan)
			}
		})
	}
}

// After a rollback the earlier version reads this file: it needs whole numbers in used and months.
func TestQuota_EarlierVersionReadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota.json")
	r, err := newQuota(path, 100, 100, newTestClock().now).reserve(5)
	if err != nil {
		t.Fatal(err)
	}
	r.settle(2_410_000, nil)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var earlier struct {
		Date   string         `json:"date"`
		Used   int            `json:"used"`
		Months map[string]int `json:"months"`
	}
	if err := json.Unmarshal(b, &earlier); err != nil || earlier.Date != "2027-01-10" || earlier.Used != 3 || earlier.Months["2027-01"] != 3 {
		t.Fatalf("err=%v read %+v from %s", err, earlier, b)
	}
}

// ─── short-term rate and concurrency ─────────────────────────────────────────

func TestGlobalRate(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	logs := captureLog(t)
	clock := newTestClock()
	mux := newMux(newLimiter(testSettings(t), clock.now))
	bad := func(path string) *httptest.ResponseRecorder {
		return serve(mux, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`x`)))
	}
	paths := []string{"/api/translate", "/api/tts", "/api/interpret", "/api/photo"}
	for i := range 20 {
		if rec := bad(paths[i%4]); rec.Code != http.StatusBadRequest {
			t.Fatalf("request %d: status=%d", i, rec.Code)
		}
	}
	rec := bad("/api/tts")
	assertErrorCode(t, rec, http.StatusTooManyRequests, codeRateLimited)
	if rec.Header().Get("Retry-After") != "5" {
		t.Errorf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}
	assertLogIncludes(t, logs.String(), "limit: endpoint=/api/tts limit_type=global_rate status=429")
	if rec := serve(mux, httptest.NewRequest(http.MethodGet, "/health", nil)); rec.Code != http.StatusOK {
		t.Errorf("/health must not be limited: %d", rec.Code)
	}
	clock.add(3 * time.Second) // 20 per minute
	if rec := bad("/api/tts"); rec.Code != http.StatusBadRequest {
		t.Errorf("status=%d after waiting", rec.Code)
	}
}

func TestConcurrency(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	s := testSettings(t)
	s.concurrency = 2
	mux := newMux(newLimiter(s, newTestClock().now))
	started, release := make(chan struct{}, 2), make(chan struct{})
	setMockTransport(t, func(*http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-release
		return nil, errors.New("network error")
	})
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { serve(mux, translateReq()) })
	}
	<-started
	<-started
	rec := serve(mux, translateReq())
	assertErrorCode(t, rec, http.StatusServiceUnavailable, codeBusy)
	if rec.Header().Get("Retry-After") != "1" {
		t.Errorf("Retry-After=%q", rec.Header().Get("Retry-After"))
	}
	// Input errors do not need a slot.
	if rec := serve(mux, httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`x`))); rec.Code != http.StatusBadRequest {
		t.Errorf("status=%d", rec.Code)
	}
	close(release)
	wg.Wait()
	newRecordingMock(t, translateReplies...)
	if rec := serve(mux, translateReq()); rec.Code != http.StatusOK {
		t.Errorf("the slots must be given back: status=%d", rec.Code)
	}
}

// ─── per-IP limits ───────────────────────────────────────────────────────────

func ipSettings(t *testing.T) limitSettings {
	t.Setenv("TRUST_PROXY_IP_HEADER", "true")
	t.Setenv("TRUSTED_PROXY_CIDRS", "172.16.0.0/12, 127.0.0.1/32")
	s := testSettings(t)
	s.ratePerMinute, s.rateBurst = 100000, 100000
	return s
}

func TestIPLimit_Proxy(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	mux := newMux(newLimiter(ipSettings(t), newTestClock().now))
	send := func(remote string, ips ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`x`))
		req.RemoteAddr = remote
		for _, ip := range ips {
			req.Header.Add("X-Real-IP", ip)
		}
		return serve(mux, req)
	}
	logs := captureLog(t)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"untrusted peer": send("203.0.113.9:1000", "198.51.100.1"),
		"no header":      send("172.18.0.1:1000"),
		"bad header":     send("172.18.0.1:1000", "198.51.100.1, 1.2.3.4"),
		"two headers":    send("172.18.0.1:1000", "198.51.100.1", "198.51.100.2"),
	} {
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeForbidden) {
			t.Errorf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
	}
	for i := range 10 {
		if rec := send("172.18.0.1:1000", "198.51.100.1"); rec.Code != http.StatusBadRequest {
			t.Fatalf("request %d: status=%d", i, rec.Code)
		}
	}
	assertErrorCode(t, send("172.18.0.1:1000", "198.51.100.1"), http.StatusTooManyRequests, codeRateLimited)
	if rec := send("[::ffff:127.0.0.1]:1000", "198.51.100.2"); rec.Code != http.StatusBadRequest {
		t.Errorf("another address: status=%d", rec.Code)
	}
	assertLogIncludes(t, logs.String(), "limit_type=untrusted_proxy status=403")
	assertLogIncludes(t, logs.String(), "limit_type=ip_rate status=429")
	assertLogExcludes(t, logs.String(), "198.51.100", "203.0.113", "172.18")
}

func TestIPLimiter(t *testing.T) {
	addr := netip.MustParseAddr
	t.Run("same key", func(t *testing.T) {
		for _, p := range [][2]string{{"1.2.3.4", "::ffff:1.2.3.4"}, {"2001:db8:1:2::1", "2001:db8:1:2:ffff::9"}} {
			if ipKey(addr(p[0])) != ipKey(addr(p[1])) {
				t.Errorf("%v must share a key", p)
			}
		}
		if ipKey(addr("2001:db8:1:2::1")) == ipKey(addr("2001:db8:1:3::1")) {
			t.Error("different /64 must not share a key")
		}
	})
	t.Run("hourly", func(t *testing.T) {
		clock := newTestClock()
		l := newIPLimiter(ipSettings(t), clock.now)
		allowed := 0
		var last string
		for range 100 { // 10 per minute for 10 minutes
			if last = l.allow(addr("1.2.3.4")); last == "" {
				allowed++
			}
			clock.add(6 * time.Second)
		}
		if last != "ip_hourly" || allowed < 60 || allowed > 70 {
			t.Errorf("allowed=%d last=%q", allowed, last)
		}
	})
	t.Run("overflow and expiry", func(t *testing.T) {
		clock := newTestClock()
		s := ipSettings(t)
		s.ipMaxKeys = 2
		l := newIPLimiter(s, clock.now)
		l.allow(addr("1.0.0.1"))
		l.allow(addr("1.0.0.2"))
		for i := range 10 {
			if got := l.allow(netip.AddrFrom4([4]byte{2, 0, 0, byte(i)})); got != "" {
				t.Fatalf("request %d: %s", i, got)
			}
		}
		if got := l.allow(addr("3.0.0.1")); got != "ip_overflow" {
			t.Fatalf("got %q", got)
		}
		if got := l.allow(addr("1.0.0.1")); got != "" {
			t.Errorf("a known address keeps its own limit: %q", got)
		}
		clock.add(ipStateTTL + time.Second)
		l.allow(addr("3.0.0.1"))
		if len(l.states) != 1 {
			t.Errorf("states=%d want 1 after the expiry", len(l.states))
		}
	})
}
