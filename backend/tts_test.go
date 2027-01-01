package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeRealtime is a local WebSocket server standing in for the OpenAI Realtime API. For each
// connection it reads one client event and sends the events; then it closes the connection, or
// waits for the client when hang is set.
type fakeRealtime struct {
	mu     sync.Mutex
	got    []json.RawMessage
	header http.Header
	model  string
	hang   bool
	gone   chan struct{} // closed when the client of a hanging connection has gone
}

func (f *fakeRealtime) requests() []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]json.RawMessage(nil), f.got...)
}

func newFakeRealtime(t *testing.T, events ...string) *fakeRealtime {
	t.Helper()
	f := &fakeRealtime{gone: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(1 << 20)
		_, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		f.mu.Lock()
		f.got = append(f.got, data)
		f.header, f.model = r.Header.Clone(), r.URL.Query().Get("model")
		f.mu.Unlock()
		for _, ev := range events {
			if c.Write(r.Context(), websocket.MessageText, []byte(ev)) != nil {
				return
			}
		}
		if f.hang {
			c.Read(context.Background())
			close(f.gone)
			return
		}
		c.Close(websocket.StatusInternalError, "SECRETREASON")
	}))
	t.Cleanup(srv.Close)
	orig := openAIRealtimeURL
	openAIRealtimeURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/v1/realtime"
	t.Cleanup(func() { openAIRealtimeURL = orig })
	return f
}

func audioDelta(pcm []byte) string {
	return `{"type":"response.output_audio.delta","delta":"` + base64.StdEncoding.EncodeToString(pcm) + `"}`
}

const responseCompleted = `{"type":"response.done","response":{"status":"completed","status_details":null}}`

// speechEvents are the events of a successful response, with each chunk as one delta.
func speechEvents(transcript string, chunks ...[]byte) []string {
	events := []string{`{"type":"session.created","session":{}}`, `{"type":"response.created","response":{"status":"in_progress"}}`}
	for _, c := range chunks {
		events = append(events, audioDelta(c))
	}
	tr, _ := json.Marshal(transcript)
	return append(events,
		`{"type":"response.output_audio.done"}`,
		`{"type":"response.output_audio_transcript.done","transcript":`+string(tr)+`}`,
		responseCompleted)
}

func TestTTSHandler_Success(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	logs := captureLog(t)
	f := newFakeRealtime(t, speechEvents("秘密の、読み上げ。", []byte{1, 0, 2}, []byte{0, 3, 0})...)
	rec := postJSON(ttsHandler, "/api/tts", `{"text":"秘密の読み上げ"}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "audio/wav" {
		t.Fatalf("status=%d type=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	wav := rec.Body.Bytes()
	if !bytes.Equal(wav[44:], []byte{1, 0, 2, 0, 3, 0}) {
		t.Errorf("the chunks must be joined in order: %v", wav[44:])
	}
	if string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" ||
		binary.LittleEndian.Uint32(wav[4:]) != uint32(len(wav)-8) || binary.LittleEndian.Uint32(wav[24:]) != 24000 ||
		binary.LittleEndian.Uint32(wav[40:]) != 6 {
		t.Errorf("bad WAV header: %v", wav[:44])
	}
	assertLogIncludes(t, logs.String(), "tts: runes=7 bytes=50 openai_ms=")
	assertLogIncludes(t, logs.String(), "spoken_match=yes")
	assertLogExcludes(t, logs.String(), "秘密", "TTS error", "test-key")

	if f.model != "gpt-realtime-2.1-mini" || f.header.Get("Authorization") != "Bearer test-key" {
		t.Errorf("model=%q", f.model)
	}
	var ev realtimeResponseCreate
	if err := json.Unmarshal(f.requests()[0], &ev); err != nil {
		t.Fatal(err)
	}
	r := ev.Response
	if ev.Type != "response.create" || r.Conversation != "none" || len(r.OutputModalities) != 1 || r.OutputModalities[0] != "audio" ||
		r.Audio.Output.Voice != "marin" || r.Audio.Output.Format != (realtimeAudioFormat{"audio/pcm", 24000}) || r.MaxOutputTokens != 270 {
		t.Errorf("unexpected request: %+v", ev)
	}
	// The text goes only into the user message, never into the instructions.
	if len(r.Input) != 1 || r.Input[0].Role != "user" || r.Input[0].Content[0] != (realtimeInputContent{"input_text", "秘密の読み上げ"}) {
		t.Errorf("unexpected input: %+v", r.Input)
	}
	if strings.Contains(r.Instructions, "秘密") || !strings.Contains(r.Instructions, "word for word") {
		t.Errorf("unexpected instructions: %q", r.Instructions)
	}
}

func TestTTSHandler_ModelAndVoiceFromEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_TTS_MODEL", "other model&x=1")
	t.Setenv("OPENAI_TTS_VOICE", "cedar")
	f := newFakeRealtime(t, speechEvents("hi", []byte{1, 0})...)
	if rec := postJSON(ttsHandler, "/api/tts", `{"text":"hi"}`); rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	if f.model != "other model&x=1" || !strings.Contains(string(f.requests()[0]), `"voice":"cedar"`) {
		t.Errorf("model=%q request=%s", f.model, f.requests()[0])
	}
}

func TestTTSHandler_UnknownProvider(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("TTS_PROVIDER", "other")
	failOnOpenAICall(t)
	assertErrorCode(t, postJSON(ttsHandler, "/api/tts", `{"text":"hi"}`), http.StatusInternalServerError, codeInternalError)
}

// Everything but a completed response with audio is a failure, and nothing from the server or the
// text reaches the client or the logs.
func TestTTSHandler_RealtimeFailures(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	audio := audioDelta([]byte{1, 0})
	failed := func(typ, code string) string {
		return `{"type":"response.done","response":{"status":"failed","status_details":{"type":"failed","error":{"type":"` + typ + `","code":"` + code + `","message":"SECRETMSG"}}}}`
	}
	for name, tc := range map[string]struct {
		events []string
		status int
		code   string
		log    string
	}{
		"error event":          {[]string{`{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","message":"SECRETMSG"}}`}, 502, codeUpstreamError, "type=invalid_request_error code=invalid_value"},
		"error without object": {[]string{`{"type":"error"}`}, 502, codeUpstreamError, "type=none code=none"},
		"billing event":        {[]string{`{"type":"error","error":{"type":"insufficient_quota","code":"insufficient_quota"}}`}, 503, codeServiceUnavailable, "limit_type=service_unavailable"},
		"failed: billing":      {[]string{audio, failed("insufficient_quota", "insufficient_quota")}, 503, codeServiceUnavailable, "limit_type=service_unavailable"},
		"failed: rate limit":   {[]string{failed("requests", "rate_limit_exceeded")}, 503, codeUpstreamBusy, "limit_type=upstream_busy"},
		"failed: server error": {[]string{failed("server_error", "x")}, 502, codeUpstreamError, "type=server_error"},
		"incomplete":           {[]string{audio, `{"type":"response.done","response":{"status":"incomplete","status_details":{"reason":"max_output_tokens"}}}`}, 502, codeUpstreamError, "status=incomplete reason=max_output_tokens"},
		"no response object":   {[]string{audio, `{"type":"response.done"}`}, 502, codeUpstreamError, "status=missing"},
		"no audio":             {[]string{responseCompleted}, 502, codeUpstreamError, "invalid audio"},
		"odd audio":            {[]string{audioDelta([]byte{1}), responseCompleted}, 502, codeUpstreamError, "invalid audio"},
		"audio not base64":     {[]string{`{"type":"response.output_audio.delta","delta":"SECRETMSG!"}`}, 502, codeUpstreamError, "not base64"},
		"not JSON":             {[]string{`SECRETMSG`}, 502, codeUpstreamError, "json syntax error"},
		"closed early":         {[]string{audio}, 502, codeUpstreamError, "connection closed (code 1011)"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			newFakeRealtime(t, tc.events...)
			rec := postJSON(ttsHandler, "/api/tts", `{"text":"SECRETTEXT"}`)
			assertErrorCode(t, rec, tc.status, tc.code)
			assertLogIncludes(t, logs.String(), tc.log)
			assertLogExcludes(t, logs.String(), "SECRETMSG", "SECRETTEXT", "SECRETREASON", "test-key")
		})
	}
}

func TestTTSHandler_AudioTooLong(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	chunk := audioDelta(make([]byte, 2<<20))
	newFakeRealtime(t, chunk, chunk, chunk, chunk, chunk, chunk, responseCompleted)
	assertErrorCode(t, postJSON(ttsHandler, "/api/tts", `{"text":"hi"}`), http.StatusBadGateway, codeUpstreamError)
}

// The deadline and a cancellation also end a response that has started, and close the connection.
func TestTTSHandler_EndsHangingConnection(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	waitGone := func(t *testing.T, f *fakeRealtime) {
		select {
		case <-f.gone:
		case <-time.After(5 * time.Second):
			t.Fatal("the connection to OpenAI was not closed")
		}
	}
	t.Run("deadline", func(t *testing.T) {
		orig := ttsDeadline
		ttsDeadline = 200 * time.Millisecond
		t.Cleanup(func() { ttsDeadline = orig })
		f := newFakeRealtime(t, audioDelta([]byte{1, 0}))
		f.hang = true
		assertErrorCode(t, postJSON(ttsHandler, "/api/tts", `{"text":"hi"}`), http.StatusGatewayTimeout, codeTimeout)
		waitGone(t, f)
	})
	t.Run("canceled", func(t *testing.T) {
		logs := captureLog(t)
		f := newFakeRealtime(t, audioDelta([]byte{1, 0}))
		f.hang = true
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		time.AfterFunc(200*time.Millisecond, cancel)
		rec := httptest.NewRecorder()
		ttsHandler(rec, httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"hi"}`)).WithContext(ctx))
		if rec.Body.Len() != 0 {
			t.Errorf("no response should be written: %s", rec.Body.String())
		}
		assertLogIncludes(t, logs.String(), "limit_type=canceled status=none")
		waitGone(t, f)
	})
}

func TestSpokenMatch(t *testing.T) {
	for _, tc := range []struct{ text, spoken, want string }{
		{"Hello, world!", "hello world", "yes"},
		{"สวัสดีครับ", "สวัสดี ครับ", "yes"},
		{"駅はどこですか", "駅は右にあります", "no"},
		{"hi", "", "unknown"},
	} {
		if got := spokenMatch(tc.text, tc.spoken); got != tc.want {
			t.Errorf("spokenMatch(%q, %q)=%s want %s", tc.text, tc.spoken, got, tc.want)
		}
	}
}

// fakeSynthesizer gives the readings in order. A reading without data is a failure.
type fakeSynthesizer struct {
	readings []speechAudio
	calls    int
}

func (f *fakeSynthesizer) synthesize(context.Context, string) (speechAudio, error) {
	r := f.readings[f.calls]
	f.calls++
	if r.data == nil {
		return speechAudio{}, errors.New("failed")
	}
	return r, nil
}

func TestSynthesizeWhole(t *testing.T) {
	reading := func(data, spoken string) speechAudio { return speechAudio{data: []byte(data), spoken: spoken} }
	for _, tc := range []struct {
		name, text string
		readings   []speechAudio
		want       string // the data of the reading used
		calls, ok  int
	}{
		{"read as written", "go home", []speechAudio{reading("first", "Go home.")}, "first", 1, 1},
		{"no transcript", "go home", []speechAudio{reading("first", "")}, "first", 1, 1},
		{"a number may be spelled out", "3 eggs", []speechAudio{reading("first", "three eggs")}, "first", 1, 1},
		{"words left out once", "go home", []speechAudio{reading("first", "go"), reading("2nd", "go home")}, "2nd", 2, 2},
		{"twice: the longer first", "go home", []speechAudio{reading("first", "go"), reading("2nd", "go")}, "first", 2, 2},
		{"twice: the longer second", "go home", []speechAudio{reading("first", "go"), reading("second", "home")}, "second", 2, 2},
		{"the second fails", "go home", []speechAudio{reading("first", "go"), {}}, "first", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSynthesizer{readings: tc.readings}
			audio, readings, err := synthesizeWhole(context.Background(), f, tc.text)
			if err != nil || string(audio.data) != tc.want || f.calls != tc.calls || readings != tc.ok {
				t.Errorf("data=%q calls=%d readings=%d err=%v", audio.data, f.calls, readings, err)
			}
		})
	}

	t.Run("the first fails", func(t *testing.T) {
		f := &fakeSynthesizer{readings: []speechAudio{{}}}
		if _, _, err := synthesizeWhole(context.Background(), f, "go home"); err == nil || f.calls != 1 {
			t.Errorf("err=%v calls=%d", err, f.calls)
		}
	})
	t.Run("no second reading after a slow first one", func(t *testing.T) {
		orig := ttsRetryWithin
		ttsRetryWithin = -1
		t.Cleanup(func() { ttsRetryWithin = orig })
		f := &fakeSynthesizer{readings: []speechAudio{reading("first", "go")}}
		if audio, _, err := synthesizeWhole(context.Background(), f, "go home"); err != nil || string(audio.data) != "first" || f.calls != 1 {
			t.Errorf("data=%q err=%v calls=%d", audio.data, err, f.calls)
		}
	})
}
