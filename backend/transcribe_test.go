package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestCallTranscribe_Request(t *testing.T) {
	var form map[string][]string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != transcriptionsURL {
			t.Errorf("url=%s", r.URL)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		form = r.MultipartForm.Value
		if len(r.MultipartForm.File["file"]) != 1 || r.MultipartForm.File["file"][0].Filename != "a.webm" {
			t.Errorf("files=%v", r.MultipartForm.File)
		}
		return fakeHTTPResponse(http.StatusOK, `{"text":" 你好 ","languages":[{"code":"ZH-CN"},{"code":""}]}`), nil
	})
	text, detected, err := callTranscribe(context.Background(), "k", "gpt-transcribe", []byte("a"), "a.webm", []string{"zh-CN", "ja", "zh-TW"}, "hint")
	if err != nil || text != "你好" || !slices.Equal(detected, []string{"zh-cn"}) {
		t.Fatalf("text=%q detected=%v err=%v", text, detected, err)
	}
	if !slices.Equal(form["languages[]"], []string{"zh", "ja"}) || !slices.Equal(form["model"], []string{"gpt-transcribe"}) ||
		!slices.Equal(form["response_format"], []string{"json"}) || !slices.Equal(form["prompt"], []string{"hint"}) {
		t.Errorf("form=%v", form)
	}
	// language and languages[] must not be sent together.
	if _, ok := form["language"]; ok {
		t.Error("language must not be sent")
	}
}

func TestCallTranscribe_Errors(t *testing.T) {
	for name, reply := range map[string]func() (*http.Response, error){
		"transport": func() (*http.Response, error) { return nil, fmt.Errorf("network error") },
		"status": func() (*http.Response, error) {
			return fakeHTTPResponse(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
		},
		"not JSON": func() (*http.Response, error) { return fakeHTTPResponse(http.StatusOK, `not json`), nil },
	} {
		t.Run(name, func(t *testing.T) {
			setMockTransport(t, func(*http.Request) (*http.Response, error) { return reply() })
			if _, _, err := callTranscribe(context.Background(), "k", "m", []byte("a"), "a.webm", nil, ""); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestResolveSpokenLanguage(t *testing.T) {
	lang := func(id string) LangInfo { l, _ := lookupLanguage(id); return l }
	for _, tc := range []struct {
		name      string
		detected  []string
		my, their string
		speaker   string
		want      string
		result    directionResult
	}{
		{"mine", []string{"ja"}, "ja", "en", "", "ja", directionFound},
		{"theirs", []string{"en"}, "ja", "en", "", "en", directionFound},
		{"the audio wins over the speaker", []string{"en"}, "ja", "en", "ja", "en", directionFound},
		{"region is ignored", []string{"en-us"}, "ja", "en", "", "en", directionFound},
		{"zh without a region", []string{"zh"}, "ja", "zh-TW", "", "zh-TW", directionFound},
		{"other region of the same language", []string{"zh-cn"}, "ja", "zh-TW", "", "zh-TW", directionFound},
		{"Mandarin", []string{"cmn"}, "ja", "zh-CN", "", "zh-CN", directionFound},
		{"simplified", []string{"zh-cn"}, "zh-TW", "zh-CN", "zh-TW", "zh-CN", directionFound},
		{"traditional (Hong Kong)", []string{"zh-hk"}, "zh-CN", "zh-TW", "", "zh-TW", directionFound},
		{"zh for both: speaker mine", []string{"zh"}, "zh-CN", "zh-TW", "zh-CN", "zh-CN", directionFound},
		{"zh for both: speaker theirs", []string{"zh"}, "zh-CN", "zh-TW", "zh-TW", "zh-TW", directionFound},
		{"zh for both: no speaker", []string{"zh"}, "zh-CN", "zh-TW", "", "", directionUnknown},
		{"mixed speech", []string{"ja", "en"}, "ja", "en", "en", "en", directionFound},
		{"one of the detected ones", []string{"fr", "en"}, "ja", "en", "ja", "en", directionFound},
		{"nothing detected", nil, "ja", "en", "en", "en", directionFound},
		{"nothing detected, no speaker", nil, "ja", "en", "", "", directionUnknown},
		{"another language", []string{"fr"}, "ja", "en", "ja", "", directionMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, tgt, result := resolveSpokenLanguage(tc.detected, lang(tc.my), lang(tc.their), tc.speaker)
			if src.ID != tc.want || result != tc.result {
				t.Fatalf("src=%q result=%d want %q %d", src.ID, result, tc.want, tc.result)
			}
			if result == directionFound && (tgt.ID == src.ID || (tgt.ID != tc.my && tgt.ID != tc.their)) {
				t.Fatalf("tgt=%q", tgt.ID)
			}
		})
	}
}

// Silence comes back as an empty text, which must not be sent to the translation.
func TestInterpret_EmptyTranscription(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	m := newRecordingMock(t, `{"text":" ","languages":[]}`)
	rec := httptest.NewRecorder()
	interpretHandler(rec, buildInterpret(t, []byte("audio"), map[string]string{"myLanguage": jaLang, "theirLanguage": enLang, "speaker": "ja"}))
	assertErrorCode(t, rec, http.StatusBadGateway, codeUpstreamError)
	if len(m.urls) != 1 {
		t.Fatalf("calls=%v", m.urls)
	}
}

func TestTranscribePrompt(t *testing.T) {
	ja, _ := lookupLanguage("ja")
	cn, _ := lookupLanguage("zh-CN")
	tw, _ := lookupLanguage("zh-TW")
	if p := transcribePrompt(ja, cn); !strings.Contains(p, "日本語の会話") || !strings.Contains(p, "这是中文对话") {
		t.Errorf("prompt=%q", p)
	}
	if p := transcribePrompt(cn, tw); strings.Count(p, "这是中文对话") != 1 {
		t.Errorf("prompt=%q", p)
	}
	for _, l := range supportedLanguages {
		if transcribePrompts[baseLangCode(l.ID)] == "" {
			t.Errorf("no prompt for %s", l.ID)
		}
	}
}

func TestLogDetectedLangs(t *testing.T) {
	for want, codes := range map[string][]string{
		"none":              nil,
		"ja":                {"ja"},
		"zh-cn+cmn+other":   {"zh-cn", "cmn", "SECRET"},
		"other+other+ja+en": {"x\ny", "zz", "ja", "en", "fr"},
	} {
		if got := logDetectedLangs(codes); got != want {
			t.Errorf("logDetectedLangs(%q)=%q want %q", codes, got, want)
		}
	}
}
