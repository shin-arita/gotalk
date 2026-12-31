package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Staging is closed to everyone without its password (docs/server-setup.md 4). nginx asks
// stagingSessionPath before it shows the page; a browser that gave the password gets a signed
// cookie with an expiry, and every /api/ request is checked here for that cookie. The password
// itself does not work for /api/, because Safari does not send it with the requests of the page.

const (
	stagingSessionPath   = "/staging/session"
	stagingCookieName    = "__Host-gotalk_staging"
	stagingCookieTTL     = 12 * time.Hour
	minStagingPassLength = 20
)

// stagingGate is nil outside staging, where nothing is checked.
type stagingGate struct {
	password string
	key      []byte
	now      func() time.Time
}

func sign(key []byte, text string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(text))
	return m.Sum(nil)
}

// newStagingGate reads APP_ENV and STAGING_PASSWORD. Staging does not start without a password
// long enough that it cannot be guessed.
func newStagingGate(now func() time.Time) (*stagingGate, error) {
	switch envOr("APP_ENV", "production") {
	case "production":
		return nil, nil
	case "staging":
	default:
		return nil, errors.New("APP_ENV must be production or staging")
	}
	password := os.Getenv("STAGING_PASSWORD")
	if len(password) < minStagingPassLength {
		return nil, errors.New("STAGING_PASSWORD must have at least 20 characters")
	}
	// The key comes from the password, so a new password makes every earlier cookie invalid.
	return &stagingGate{password: password, key: sign([]byte(password), "gotalk staging cookie v1"), now: now}, nil
}

// token returns "<expiry in Unix seconds>.<signature>".
func (g *stagingGate) token(expiry time.Time) string {
	exp := strconv.FormatInt(expiry.Unix(), 10)
	return exp + "." + base64.RawURLEncoding.EncodeToString(sign(g.key, exp))
}

func (g *stagingGate) validToken(token string) bool {
	exp, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, sign(g.key, exp)) {
		return false
	}
	sec, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && g.now().Before(time.Unix(sec, 0))
}

func (g *stagingGate) hasCookie(r *http.Request) bool {
	c, err := r.Cookie(stagingCookieName)
	return err == nil && g.validToken(c.Value)
}

// session answers nginx (auth_request): 204 to show the page, 401 to ask for the password. The
// user name is not checked.
func (g *stagingGate) session(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, password, ok := r.BasicAuth(); ok && hmac.Equal(sign(g.key, password), sign(g.key, g.password)) {
		http.SetCookie(w, &http.Cookie{
			Name: stagingCookieName, Value: g.token(g.now().Add(stagingCookieTTL)), Path: "/",
			MaxAge: int(stagingCookieTTL / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	} else if !g.hasCookie(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="GoTalk staging", charset="UTF-8"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// wrap lets only requests with a valid cookie reach the API. /health stays open for the deploy
// script; nginx does not pass it on.
func (g *stagingGate) wrap(next http.Handler) http.Handler {
	if g == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == stagingSessionPath:
			g.session(w, r)
		case r.URL.Path == "/health" || g.hasCookie(r):
			next.ServeHTTP(w, r)
		default:
			logLimit("staging", "no_staging_session", http.StatusForbidden)
			writeError(w, http.StatusForbidden, codeForbidden, "forbidden")
		}
	})
}
