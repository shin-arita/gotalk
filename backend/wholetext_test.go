package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLeftPartOut(t *testing.T) {
	for _, tc := range []struct {
		source, back string
		want         bool
	}{
		{"My name is Shin Arita", "Shin Arita", true},
		{"My name is Shin Arita.", "shin arita.", true},
		{"私の名前は有田新です", "有田新", true},
		{"Where is the bus stop? I am late.", "Where is the bus stop?", true},
		{"My name is Shin Arita", "My name is Shin Arita.", false},
		{"My name is Shin Arita", "I am Shin Arita.", false},
		{"Shin Arita", "Shin Arita", false},
		{"Water, please.", "Water.", true},
		{"Could I have a glass of water, please?", "Could I have a glass of water?", false},
		{"Hello", "", false},
		{"!?", "!", false},
	} {
		if got := leftPartOut(tc.source, tc.back); got != tc.want {
			t.Errorf("%q, back %q: %v", tc.source, tc.back, got)
		}
	}
}

func TestWholeTextRuleInThePrompts(t *testing.T) {
	en, _ := lookupLanguage("en")
	ja, _ := lookupLanguage("ja")
	if p := translatePrompt(en, ja, "x"); !strings.Contains(p, wholeTextRule) {
		t.Error(p)
	}
}

// The typed "My name is Shin Arita" came back as "シン・アリタ" (found on the staging server).
func TestTranslateHandler_PartLeftOut(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const text = "My name is Shin Arita"
	part := openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"シン・アリタ"}`)
	whole := "私の名前はシン・アリタです"
	for _, tc := range []struct {
		name, want string
		replies    []string
		calls      int
	}{
		{"translated again", whole, []string{part, openAITextResponse("Shin Arita"), openAITextResponse(whole), openAITextResponse("My name is Shin Arita")}, 4},
		{"still a part: no third translation", "シン・アリタ", []string{part, openAITextResponse("Shin Arita"), openAITextResponse("シン・アリタ"), openAITextResponse("Shin Arita")}, 4},
		{"whole at once", whole, []string{openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"` + whole + `"}`), openAITextResponse("My name is Shin Arita")}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newRecordingMock(t, tc.replies...)
			rec := postJSON(translateHandler, "/api/translate", `{"text":"`+text+`","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`)
			var res TranslateResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &res); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if res.TranslatedText != tc.want || res.TtsText != tc.want || len(mock.inputs) != tc.calls {
				t.Errorf("result=%+v calls=%d", res, len(mock.inputs))
			}
			if !strings.Contains(mock.inputs[0].Input, wholeTextRule) {
				t.Error("the first prompt does not have the rule")
			}
			if tc.calls == 4 && !(strings.Contains(mock.inputs[2].Input, wholeTextRetry) && strings.Contains(mock.inputs[2].Input, text)) {
				t.Errorf("the second translation: %s", mock.inputs[2].Input)
			}
		})
	}
}

func TestInterpretHandler_PartLeftOut(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	mock := newRecordingMock(t, openAITextResponse("シン・アリタ"), openAITextResponse("Shin Arita"), openAITextResponse("私の名前はシン・アリタです"), openAITextResponse("My name is Shin Arita"))
	req, err := buildInterpretRequestWithTranscript(testRecording, `{"id":"en","label":"English"}`, `{"id":"ja","label":"Japanese"}`, "en", "My name is Shin Arita")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "私の名前はシン・アリタです") || len(mock.inputs) != 4 {
		t.Errorf("status=%d calls=%d body=%s", rec.Code, len(mock.inputs), rec.Body.String())
	}
}
