package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMaxUnits(t *testing.T) {
	long := strings.Repeat("あ", 500)
	if got := ttsMaxOutputTokens("あ"); got != 210 {
		t.Errorf("one character: %d tokens", got)
	}
	if got := ttsMaxOutputTokens(long); got != maxTTSOutputTokens {
		t.Errorf("500 characters: %d tokens", got)
	}
	for name, tc := range map[string][2]int{
		"translation":      {responsesMaxUnits(3000, 0, maxOutputTokens), 1},
		"long translation": {responsesMaxUnits(6000, 0, maxOutputTokens), 2},
		"photo":            {responsesMaxUnits(4000, photoImageTokens, 4096), 4},
		"short text":       {ttsMaxUnits(1000, ttsMaxOutputTokens("あ")), 5},
		"500 characters":   {ttsMaxUnits(2500, ttsMaxOutputTokens(long)), 84},
		"60 seconds":       {transcriptionUnits, max(transcriptionUnits, unitsFor(60*transcriptionSecondNano))},
	} {
		if tc[0] != tc[1] {
			t.Errorf("%s: %d units want %d", name, tc[0], tc[1])
		}
	}
}

func TestReportedCost(t *testing.T) {
	type costFunc = func(json.RawMessage) (int64, error)
	for _, tc := range []struct {
		name  string
		cost  costFunc
		usage string
		want  int64 // -1: the reservation is kept
	}{
		{"responses", responsesCost, `{"input_tokens":400,"output_tokens":30}`, 65_000},
		{"responses without output", responsesCost, `{"input_tokens":400}`, -1},
		{"responses negative", responsesCost, `{"input_tokens":-1,"output_tokens":1}`, -1},
		{"responses missing", responsesCost, ``, -1},
		{"responses wrong type", responsesCost, `"x"`, -1},
		{"transcription", transcriptionCost, `{"type":"duration","seconds":5}`, 375_000},
		{"transcription tokens have no price", transcriptionCost, `{"type":"tokens","input_tokens":50,"output_tokens":9}`, -1},
		{"tts", ttsCost, `{"input_tokens":100,"output_tokens":121,"output_token_details":{"text_tokens":30,"audio_tokens":91}}`, 1_952_000},
		{"tts without details is all audio", ttsCost, `{"input_tokens":0,"output_tokens":100}`, 2_000_000},
		{"tts inconsistent", ttsCost, `{"input_tokens":0,"output_tokens":1,"output_token_details":{"text_tokens":2}}`, -1},
		{"tts missing", ttsCost, ``, -1},
	} {
		got, err := tc.cost(json.RawMessage(tc.usage))
		if tc.want < 0 {
			if !errors.Is(err, errNoUsage) {
				t.Errorf("%s: err=%v", tc.name, err)
			}
		} else if err != nil || got != tc.want {
			t.Errorf("%s: cost=%d err=%v want %d", tc.name, got, err, tc.want)
		}
	}
}

func TestCheckPricedModels(t *testing.T) {
	for _, m := range pricedModels {
		t.Setenv(m[0], "")
	}
	if err := checkPricedModels(); err != nil {
		t.Fatal(err)
	}
	for _, m := range pricedModels {
		t.Setenv(m[0], m[1])
	}
	if err := checkPricedModels(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_VISION_MODEL", "gpt-6-astra")
	if err := checkPricedModels(); err == nil {
		t.Fatal("a model without a price must stop the start")
	}
}

// The unused part of the reservation goes back when OpenAI tells the usage, on every endpoint.
func TestQuota_SettledByHandlers(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	reply := func(output, usage string) *http.Response {
		b, _ := json.Marshal(output)
		return fakeHTTPResponse(http.StatusOK, `{"status":"completed","usage":`+usage+`,"output":[{"content":[{"type":"output_text","text":`+string(b)+`}]}]}`)
	}
	t.Run("photo", func(t *testing.T) {
		for usage, want := range map[string]int{`{"input_tokens":3000,"output_tokens":100}`: 1, `null`: 4} {
			s := testSettings(t)
			setMockTransport(t, func(*http.Request) (*http.Response, error) { return reply(`{"lines":[]}`, usage), nil })
			serve(newMux(newLimiter(s, newTestClock().now)), buildPhoto(t, testImage(t, "jpeg"), "["+enLang+","+jaLang+"]"))
			if got := savedQuota(t, s.quotaFile).Used; got != want {
				t.Errorf("usage=%s: used=%d want %d", usage, got, want)
			}
		}
	})
	t.Run("interpret", func(t *testing.T) {
		s := testSettings(t)
		setMockTransport(t, func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/transcriptions") {
				return fakeHTTPResponse(http.StatusOK, `{"text":"hello","languages":[{"code":"en"}],"usage":{"type":"duration","seconds":5}}`), nil
			}
			return reply("こんにちは", `{"input_tokens":300,"output_tokens":10}`), nil
		})
		rec := serve(newMux(newLimiter(s, newTestClock().now)), buildInterpret(t, testRecording, map[string]string{"myLanguage": jaLang, "theirLanguage": enLang}))
		// 5 seconds of audio, and two calls of 300 input and 10 output tokens.
		if got := savedQuota(t, s.quotaFile).UsedNano; rec.Code != http.StatusOK || got != 375_000+2*42_500 {
			t.Errorf("status=%d used=%d want 460000 (the sum of the costs, less than one unit)", rec.Code, got)
		}
	})
}

// With one call left, only one of four requests at the same time reaches OpenAI.
func TestQuota_LastCallIsNotShared(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, limited := range []string{"day", "month"} {
		t.Run(limited, func(t *testing.T) {
			s := testSettings(t)
			if limited == "day" {
				s.dailyUnits = 4
			} else {
				s.monthlyUnits = 4
			}
			mux := newMux(newLimiter(s, newTestClock().now))
			var mu sync.Mutex
			calls := 0
			setMockTransport(t, func(r *http.Request) (*http.Response, error) {
				_, _ = io.Copy(io.Discard, r.Body)
				mu.Lock()
				calls++
				mu.Unlock()
				return nil, errors.New("network error")
			})
			codes := make([]*httptest.ResponseRecorder, 4)
			var wg sync.WaitGroup
			for i := range codes {
				req := buildPhoto(t, testImage(t, "jpeg"), "["+enLang+","+jaLang+"]")
				wg.Go(func() { codes[i] = serve(mux, req) })
			}
			wg.Wait()
			refused := 0
			for _, rec := range codes {
				if rec.Code == http.StatusTooManyRequests && rec.Header().Get("Retry-After") != "" {
					refused++
				}
			}
			if calls != 1 || refused != 3 {
				t.Errorf("calls=%d refused=%d want 1 and 3", calls, refused)
			}
		})
	}
}

func TestSecondsToNextMonth(t *testing.T) {
	if got := secondsToNextMonth(time.Date(2027, 12, 31, 23, 59, 0, 0, time.UTC)); got != 60 {
		t.Errorf("got %d want 60", got)
	}
}

// The release used on the server turns the per-IP limits on by itself.
func TestReleaseComposeTrustsProxy(t *testing.T) {
	b, err := os.ReadFile("../deploy/compose.release.yml")
	if err != nil {
		t.Skip("deploy is not available")
	}
	for _, want := range []string{"TRUST_PROXY_IP_HEADER=true", "TRUSTED_PROXY_CIDRS=172.16.0.0/12", "IP_RATE_LIMIT_PER_MINUTE=10", "IP_RATE_LIMIT_PER_HOUR=60"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("deploy/compose.release.yml has no %s", want)
		}
	}
}
