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

// The typed "My name is Shin Arita" came back as "シン・アリタ" (found on the staging server). A Japanese name
// has a placeholder now (TestEnglishToFamilyNameFirst), so this has a Western one.
func TestTranslateHandler_PartLeftOut(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const text = "My name is Michael Jackson"
	part := openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"マイケル・ジャクソン"}`)
	whole := "私の名前はマイケル・ジャクソンです"
	for _, tc := range []struct {
		name, want string
		replies    []string
		calls      int
	}{
		{"translated again", whole, []string{part, openAITextResponse("Michael Jackson"), openAITextResponse(whole), openAITextResponse("My name is Michael Jackson")}, 4},
		{"still a part: no third translation", "マイケル・ジャクソン", []string{part, openAITextResponse("Michael Jackson"), openAITextResponse("マイケル・ジャクソン"), openAITextResponse("Michael Jackson")}, 4},
		{"whole at once", whole, []string{openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"` + whole + `"}`), openAITextResponse("My name is Michael Jackson")}, 2},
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
	mock := newRecordingMock(t, openAITextResponse("マイケル・ジャクソン"), openAITextResponse("Michael Jackson"), openAITextResponse("私の名前はマイケル・ジャクソンです"), openAITextResponse("My name is Michael Jackson"))
	req, err := buildInterpretRequestWithTranscript(testRecording, `{"id":"en","label":"English"}`, `{"id":"ja","label":"Japanese"}`, "en", "My name is Michael Jackson")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "私の名前はマイケル・ジャクソンです") || len(mock.inputs) != 4 {
		t.Errorf("status=%d calls=%d body=%s", rec.Code, len(mock.inputs), rec.Body.String())
	}
}
