package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testStagingPassword = "a-long-staging-password"

func testGate(t *testing.T, password string, clock *testClock) *stagingGate {
	t.Helper()
	t.Setenv("APP_ENV", "staging")
	t.Setenv("STAGING_PASSWORD", password)
	g, err := newStagingGate(clock.now)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestNewStagingGate(t *testing.T) {
	for _, tc := range []struct {
		env, password string
		gate, ok      bool
	}{
		{"", "", false, true}, {"production", testStagingPassword, false, true}, {"staging", testStagingPassword, true, true},
		{"staging", "", false, false}, {"staging", "short", false, false}, {"stagin", testStagingPassword, false, false},
	} {
		t.Setenv("APP_ENV", tc.env)
		t.Setenv("STAGING_PASSWORD", tc.password)
		if g, err := newStagingGate(time.Now); (g != nil) != tc.gate || (err == nil) != tc.ok {
			t.Errorf("%+v: gate=%v err=%v", tc, g != nil, err)
		}
	}
}

func TestStagingGate(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	clock := newTestClock()
	g := testGate(t, testStagingPassword, clock)
	h := g.wrap(newMux(newLimiter(testSettings(t), clock.now)))

	session := func(h http.Handler, password string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, stagingSessionPath, nil)
		if password != "" {
			req.SetBasicAuth("anyone", password)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		return serve(h, req)
	}
	for name, password := range map[string]string{"no password": "", "wrong password": testStagingPassword + "x"} {
		rec := session(h, password)
		if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Basic ") || len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s: status=%d headers=%v", name, rec.Code, rec.Header())
		}
	}
	rec := session(h, testStagingPassword)
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusNoContent || len(cookies) != 1 {
		t.Fatalf("status=%d cookies=%v", rec.Code, cookies)
	}
	c := cookies[0]
	if c.Name != stagingCookieName || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" || c.MaxAge != 12*60*60 {
		t.Errorf("cookie=%+v", c)
	}
	if rec := session(h, "", c); rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 0 {
		t.Errorf("with the cookie: status=%d", rec.Code)
	}

	failOnOpenAICall(t)
	other := testGate(t, "another-staging-password", clock)
	refused := map[string]*http.Cookie{
		"none":                      nil,
		"empty":                     {Name: c.Name, Value: ""},
		"made up":                   {Name: c.Name, Value: "9999999999.AAAA"},
		"longer expiry":             {Name: c.Name, Value: "9" + c.Value},
		"no signature":              {Name: c.Name, Value: strings.SplitN(c.Value, ".", 2)[0] + "."},
		"expired":                   {Name: c.Name, Value: g.token(clock.now())},
		"signed for another":        {Name: c.Name, Value: other.token(clock.now().Add(time.Hour))},
		"under another cookie name": {Name: "gotalk_production", Value: c.Value},
	}
	for name, cookie := range refused {
		for _, path := range []string{"/api/translate", "/api/tts", "/api/interpret", "/api/photo", "/", "/api/other"} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"text":"hello"}`))
			req.SetBasicAuth("anyone", testStagingPassword) // the password alone is not enough here
			if cookie != nil {
				req.AddCookie(cookie)
			}
			if rec := serve(h, req); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), codeForbidden) {
				t.Errorf("%s %s: status=%d", name, path, rec.Code)
			}
		}
	}

	newRecordingMock(t, translateReplies...)
	req := translateReq()
	req.AddCookie(c)
	if rec := serve(h, req); rec.Code != http.StatusOK {
		t.Errorf("with the cookie: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := serve(h, httptest.NewRequest(http.MethodGet, "/health", nil)); rec.Code != http.StatusOK {
		t.Errorf("/health: status=%d", rec.Code)
	}

	// A new password makes the earlier cookie invalid, a restart with the same one does not.
	if rec := session(other.wrap(http.NotFoundHandler()), "", c); rec.Code != http.StatusUnauthorized {
		t.Errorf("after a password change: status=%d", rec.Code)
	}
	if rec := session(testGate(t, testStagingPassword, clock).wrap(http.NotFoundHandler()), "", c); rec.Code != http.StatusNoContent {
		t.Errorf("after a restart: status=%d", rec.Code)
	}
	clock.add(stagingCookieTTL)
	if rec := session(h, "", c); rec.Code != http.StatusUnauthorized {
		t.Errorf("after the expiry: status=%d", rec.Code)
	}
}

func TestStagingGate_ProductionIsOpen(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("APP_ENV", "")
	g, err := newStagingGate(time.Now)
	if err != nil {
		t.Fatal(err)
	}
	h := g.wrap(newMux(testLimiter(t)))
	newRecordingMock(t, translateReplies...)
	if rec := serve(h, translateReq()); rec.Code != http.StatusOK {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := serve(h, httptest.NewRequest(http.MethodGet, stagingSessionPath, nil)); rec.Code != http.StatusNotFound {
		t.Errorf("%s: status=%d", stagingSessionPath, rec.Code)
	}
}
