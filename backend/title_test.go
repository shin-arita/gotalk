package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDropJapaneseTitles(t *testing.T) {
	for _, tc := range []struct{ src, source, translated, want string }{
		{"ja", "山田花子さんはいますか", "Is Hanako Yamada-san here?", "Is Hanako Yamada here?"},
		{"ja", "田中さんと鈴木さんの車です", "It is Tanaka-san and Suzuki-san's car.", "It is Tanaka and Suzuki's car."},
		{"ja", "田中さん", "Tanaka\u2011san", "Tanaka"},
		{"ja", "田中様、太郎くん、花ちゃん", "Tanaka-sama, Taro-kun, Hana-chan", "Tanaka, Taro, Hana"},
		{"ja", "丸山さんはいますか", "Is Maruyama-san here?", "Is Maruyama here?"},
		{"ja", "山田さんです", "Đây là Yamada-san.", "Đây là Yamada."},
		// what only looks like a title stays
		{"ja", "富士山に田中さんと登りました", "I climbed Fuji-san with Tanaka.", "I climbed Fuji-san with Tanaka."},
		{"ja", "富士山は高いです", "Fuji-san is high.", "Fuji-san is high."},
		{"ja", "キム・ジサンさんです", "This is Kim Ji-san.", "This is Kim Ji-san."},
		{"ja", "パク・チャンさんです", "This is Park-chan.", "This is Park-chan."},
		{"ja", "田中さんの「さん」は何ですか", "What is the \"-san\" of Tanaka?", "What is the \"-san\" of Tanaka?"},
		{"ja", "田中さんの三段のもの", "Tanaka's X-sante", "Tanaka's X-sante"},
		{"en", "Is Tanaka-san here?", "Tanaka-san さん", "Tanaka-san さん"},
	} {
		if got := dropJapaneseTitles(LangInfo{ID: tc.src}, tc.source, tc.translated); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.source, got, tc.want)
		}
	}
}

// Every prompt has the rules of its direction, and only those.
func TestPersonRulesInPrompts(t *testing.T) {
	rules := []string{japaneseTitleDrop, japaneseTitleThai, japaneseTitleKo, thaiSpeaker}
	check := func(name, prompt string, want ...string) {
		t.Helper()
		for _, rule := range rules {
			wanted := false
			for _, w := range want {
				wanted = wanted || w == rule
			}
			if strings.Contains(prompt, rule) != wanted {
				t.Errorf("%s: rule %q, want %v: %s", name, rule, wanted, prompt)
			}
		}
	}
	for _, tc := range []struct {
		src, tgt   string
		rules, bck []string
	}{
		{"ja", "en", []string{japaneseTitleDrop}, nil},
		{"ja", "zh-CN", []string{japaneseTitleDrop}, nil},
		{"ja", "ko", []string{japaneseTitleKo}, nil},
		{"ja", "th", []string{japaneseTitleThai, thaiSpeaker}, nil},
		{"en", "th", []string{thaiSpeaker}, nil},
		{"th", "ja", nil, []string{japaneseTitleThai, thaiSpeaker}},
		{"en", "ja", nil, []string{japaneseTitleDrop}},
		{"en", "ko", nil, nil},
	} {
		src, _ := lookupLanguage(tc.src)
		tgt, _ := lookupLanguage(tc.tgt)
		name := tc.src + " → " + tc.tgt
		check(name, translatePrompt(src, tgt, "x"), tc.rules...)
		check(name+", back", backTranslatePrompt(src, tgt, "x"), tc.bck...)
		both := append(append([]string{}, tc.rules...), tc.bck...)
		check(name+", photo", photoPrompt(src, tgt), both...)
		check(name+", photo the other way", photoPrompt(tgt, src), both...)
	}
}

// -san is removed on each path: with a placeholder, without one, in the back-translation, and in a photo.
func TestHandlers_DropJapaneseTitles(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const langs = `[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]`
	detected := func(src, tgt, text string) string {
		return openAITextResponse(`{"sourceLanguage":"` + src + `","targetLanguage":"` + tgt + `","translatedText":"` + text + `"}`)
	}
	for _, tc := range []struct {
		name, text string
		replies    []string
		want       []string
	}{
		{"protected", "山田花子さんはいますか", []string{openAITextResponse("Is __GT_PROPN_000__-san here?"), openAITextResponse("__GT_PROPN_000__さんはいますか")},
			[]string{`"translatedText":"Is Hanako Yamada here?"`, `"ttsText":"Is Hanako Yamada here?"`, `"backTranslation":"山田花子さんはいますか"`}},
		{"not protected", "キムさんはいますか", []string{detected("ja", "en", "Is Kim-san here?"), openAITextResponse("キムさんはいますか")},
			[]string{`"translatedText":"Is Kim here?"`, `"ttsText":"Is Kim here?"`}},
		{"back", "Is Kim here?", []string{detected("en", "ja", "キムさんはいますか"), openAITextResponse("Is Kim-san here?")},
			[]string{`"translatedText":"キムさんはいますか"`, `"backTranslation":"Is Kim here?"`}},
	} {
		mock := newRecordingMock(t, tc.replies...)
		rec := postJSON(translateHandler, "/api/translate", `{"text":"`+tc.text+`","languages":`+langs+`}`)
		if tc.name != "back" && !strings.Contains(mock.inputs[0].Input, japaneseTitleDrop) {
			t.Errorf("%s: prompt: %s", tc.name, mock.inputs[0].Input)
		}
		checkBody(t, tc.name, rec, tc.want)
	}

	newRecordingMock(t, openAITextResponse("Is __GT_PROPN_000__-san here?"), openAITextResponse("__GT_PROPN_000__さんはいますか"))
	req, err := buildInterpretRequestWithTranscript(testRecording, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`, "ja", "山田花子さんはいますか")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	checkBody(t, "interpret", rec, []string{`"translatedText":"Is Hanako Yamada here?"`, `"ttsText":"Is Hanako Yamada here?"`})

	newPhotoMock(t, http.StatusOK, photoText(photoLinesJSON(line("担当 田中さん", "ja", "Contact: Tanaka-san", "en"))))
	checkBody(t, "photo", postPhoto(t, testImage(t, "jpeg"), langs), []string{`"translation":"Contact: Tanaka"`, `"translatedText":"Contact: Tanaka"`, `"ttsText":"Contact: Tanaka"`})
}

func checkBody(t *testing.T, name string, rec *httptest.ResponseRecorder, want []string) {
	t.Helper()
	for _, w := range want {
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), w) {
			t.Errorf("%s: status=%d body=%s, want %s", name, rec.Code, rec.Body.String(), w)
		}
	}
}
