package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestNameOrder_Protected(t *testing.T) {
	for _, tc := range []struct{ text, en, ko string }{
		// both parts known: the order of the target language
		{"田中太郎です", "Taro Tanakaです", "Tanaka Taroです"},
		{"私は山田花子です", "私はHanako Yamadaです", "私はYamada Hanakoです"},
		{"私の名前は有田シンです", "私の名前はShin Aritaです", "私の名前はArita Shinです"},
		// the given name is not in the dictionary, but the speaker introduces themself
		{"私の名前は有田新です 駅はどこですか", "私の名前はShin Aritaです 駅はどこですか", "私の名前はArita Shinです 駅はどこですか"},
		{"私は有田新と申します", "私はShin Aritaと申します", "私はArita Shinと申します"},
		{"僕の名前は中村さくらです", "僕の名前はSakura Nakamuraです", "僕の名前はNakamura Sakuraです"},
		// not known which part is which, or not a full name: nothing is swapped
		{"太郎田中です", "Taro Tanakaです", "Taro Tanakaです"},
		{"田中山田です", "Tanaka山田です", "Tanaka山田です"},
		{"私の名前は佐藤陽葵です", "私の名前はSato Yo葵です", "私の名前はSato Yo葵です"},
		{"田中です", "Tanakaです", "Tanakaです"},
		{"有田さんです", "Aritaさんです", "Aritaさんです"},
		// places and organizations are not taken for a name
		{"大学の名前は福岡大学です", "大学の名前はFukuokadaigakuです", "大学の名前はFukuokadaigakuです"},
		{"名前は福岡大学です", "名前はFukuokadaigakuです", "名前はFukuokadaigakuです"},
		{"私は福岡大学です", "私はFukuokadaigakuです", "私はFukuokadaigakuです"},
		{"名前は田中商店です", "名前はTanaka商店です", "名前はTanaka商店です"},
		{"私の会社は田中商店と申します", "私の会社はTanaka商店と申します", "私の会社はTanaka商店と申します"},
		{"私の名前は京都市です", "私の名前はKyoto市です", "私の名前はKyoto市です"},
		{"駅の名前は博多駅です", "駅の名前はHakata駅です", "駅の名前はHakata駅です"},
		// an English name is never reversed nor written in katakana
		{"My name is Shin Arita", "My name is Shin Arita", "My name is Shin Arita"},
		{"My name is Michael Jackson", "My name is Michael Jackson", "My name is Michael Jackson"},
	} {
		entries, err := extractAllProperNouns(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		raw := replacePlaceholders(tc.text, entries)
		for lang, want := range map[string]string{"en": tc.en, "th": tc.en, "ko": tc.ko, "zh-CN": tc.ko, "zh-TW": tc.ko, "vi": tc.ko, "ja": tc.text} {
			if got := restoreForLang(raw, entries, lang); got != want {
				t.Errorf("%s into %s: %q, want %q", tc.text, lang, got, want)
			}
			if got := restoreWithRomanized(raw, entries, lang); lang != "ja" && got != want {
				t.Errorf("%s into %s, read aloud: %q, want %q", tc.text, lang, got, want)
			}
		}
	}
}

func TestNameOrderRules(t *testing.T) {
	for _, tc := range []struct{ src, tgt, rule, back string }{
		{"ja", "en", nameOrderSwap, nameOrderBack}, {"ja", "th", nameOrderSwap, nameOrderBack},
		{"ja", "ko", nameOrderKeep, nameOrderKeep}, {"ja", "vi", nameOrderKeep, nameOrderKeep},
		{"en", "ja", nameOrderFamilyFirst, nameOrderSwap}, {"th", "ja", nameOrderFamilyFirst, nameOrderSwap},
		{"en", "ko", nameOrderFamilyFirst, nameOrderSwap}, {"th", "zh-TW", nameOrderFamilyFirst, nameOrderSwap},
		{"en", "zh-CN", nameOrderFamilyFirst, nameOrderSwap}, {"en", "vi", nameOrderFamilyFirst, nameOrderSwap},
		{"zh-CN", "en", nameOrderSwap, nameOrderFamilyFirst}, {"ko", "th", nameOrderSwap, nameOrderFamilyFirst},
		{"ko", "ja", nameOrderKeep, nameOrderKeep}, {"en", "th", nameOrderKeep, nameOrderKeep},
	} {
		src, _ := lookupLanguage(tc.src)
		tgt, _ := lookupLanguage(tc.tgt)
		if p := translatePrompt(src, tgt, "x"); !strings.Contains(p, tc.rule) {
			t.Errorf("%s → %s: %s", tc.src, tc.tgt, p)
		}
		if p := backTranslatePrompt(src, tgt, "x"); !strings.Contains(p, tc.back) {
			t.Errorf("%s → %s, back: %s", tc.src, tc.tgt, p)
		}
		// A pair gets the rule of each direction, whatever the order of the two languages.
		for _, pair := range []string{photoPrompt(src, tgt), photoPrompt(tgt, src)} {
			for _, rule := range []string{nameOrderSwap, nameOrderKeep, nameOrderFamilyFirst} {
				if want := rule == nameOrderRule(tc.src, tc.tgt) || rule == nameOrderRule(tc.tgt, tc.src); strings.Contains(pair, rule) != want {
					t.Errorf("%s and %s: rule %q, want %v: %s", tc.src, tc.tgt, rule, want, pair)
				}
			}
		}
	}
}

// The katakana form アリタ シン once came out in Korean and Thai too: it must be only in
// the prompt for Japanese.
func TestNameRules_KatakanaOnlyForJapanese(t *testing.T) {
	langs := []string{"ja", "en", "zh-CN", "zh-TW", "ko", "th", "vi"}
	for _, s := range langs {
		for _, d := range langs {
			if s == d {
				continue
			}
			src, _ := lookupLanguage(s)
			tgt, _ := lookupLanguage(d)
			p := translatePrompt(src, tgt, "x")
			if strings.Contains(p, nameInJapanese) != (d == "ja") {
				t.Errorf("%s → %s: %s", s, d, p)
			}
			if strings.Contains(p, "アリタ") != (d == "ja") {
				t.Errorf("%s → %s has the katakana name: %s", s, d, p)
			}
		}
	}
}

// Only names from countries that put the family name first are swapped.
func TestNameOrderFamilyFirst_KeepsOtherNames(t *testing.T) {
	for _, want := range []string{"Michael Jackson", "Emily Tanaka", "only one part", "you are not sure", "same order as in the input"} {
		if !strings.Contains(nameOrderFamilyFirst, want) {
			t.Errorf("the rule does not have %q", want)
		}
	}
}

// "My name is" goes through the protection, which keeps the name as it was said, only between English
// and Thai. In the other languages OpenAI gets the name itself and the rule for the order, unless it is
// a Japanese full name (TestEnglishToFamilyNameFirst).
func TestEnglishIntroName_ByTarget(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const text = "My name is Emily Tanaka"
	for _, tc := range []struct {
		tgt       string
		protected bool
	}{{"th", true}, {"ja", false}, {"ko", false}, {"vi", false}, {"zh-CN", false}, {"zh-TW", false}} {
		tgt, _ := lookupLanguage(tc.tgt)
		en := `{"id":"en","label":"English"}`
		other := `{"id":"` + tgt.ID + `","label":"` + tgt.Label + `"}`
		replies := []string{openAITextResponse("X __GT_PROPN_000__"), openAITextResponse("My name is __GT_PROPN_000__")}
		if !tc.protected {
			replies = []string{openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"` + tc.tgt + `","translatedText":"X Tanaka Emily"}`), openAITextResponse(text)}
		}
		for _, langs := range []string{"[" + en + "," + other + "]", "[" + other + "," + en + "]"} {
			mock := newRecordingMock(t, replies...)
			rec := postJSON(translateHandler, "/api/translate", `{"text":"`+text+`","languages":`+langs+`}`)
			checkIntroName(t, "translate "+langs, rec, mock, tc.tgt, tc.protected)
		}
		if !tc.protected {
			replies[0] = openAITextResponse("X Tanaka Emily")
		}
		mock := newRecordingMock(t, replies...)
		req, err := buildInterpretRequestWithTranscript(testRecording, other, en, "en", text)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		interpretHandler(rec, req)
		checkIntroName(t, "interpret "+tc.tgt, rec, mock, tc.tgt, tc.protected)
	}
}

func checkIntroName(t *testing.T, name string, rec *httptest.ResponseRecorder, mock *recordingMock, tgt string, protected bool) {
	t.Helper()
	want := "X Tanaka Emily"
	if protected {
		want = "X Emily Tanaka"
	}
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"sourceLanguage":"en"`) || !strings.Contains(body, `"targetLanguage":"`+tgt+`"`) || !strings.Contains(body, want) {
		t.Errorf("%s: status=%d body=%s", name, rec.Code, body)
	}
	if first := mock.inputs[0].Input; len(mock.inputs) != 2 || strings.Contains(first, "My name is Emily Tanaka\"") == protected || strings.Contains(first, nameOrderFamilyFirst) == protected {
		t.Errorf("%s: calls=%d prompt=%s", name, len(mock.inputs), first)
	}
}

// A name the dictionary does not know reaches OpenAI as it is, with the rule for the order.
func TestTranslateHandler_NameOrderRuleInThePrompts(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, tc := range []struct{ text, source, target, rule, back string }{
		{"わたしのなまえはありたひなたです", "ja", "en", nameOrderSwap, nameOrderBack},
		{"my name is minjun kim", "en", "ja", nameOrderFamilyFirst, nameOrderSwap},
	} {
		mock := newRecordingMock(t, openAITextResponse(`{"sourceLanguage":"`+tc.source+`","targetLanguage":"`+tc.target+`","translatedText":"x"}`), openAITextResponse("back"))
		req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(`{"text":"`+tc.text+`","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		translateHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", tc.text, rec.Code, rec.Body.String())
		}
		if len(mock.inputs) != 2 || !strings.Contains(mock.inputs[0].Input, tc.rule) || !strings.Contains(mock.inputs[1].Input, tc.back) {
			t.Errorf("%s: prompts=%+v", tc.text, mock.inputs)
		}
	}
}

// A name goes to OpenAI with the rule for katakana only when Japanese is a target language.
func TestNameFormRule(t *testing.T) {
	for _, tc := range []struct {
		src, tgt   string
		want, pair bool
	}{
		{"en", "ja", true, true}, {"th", "ja", true, true}, {"ja", "en", false, true}, {"en", "th", false, false},
	} {
		src, _ := lookupLanguage(tc.src)
		tgt, _ := lookupLanguage(tc.tgt)
		p := translatePrompt(src, tgt, "x")
		if strings.Contains(p, nameInJapanese) != tc.want || !strings.Contains(p, properNounRule) {
			t.Errorf("%s → %s: %s", tc.src, tc.tgt, p)
		}
		if p := photoPrompt(src, tgt); strings.Contains(p, nameInJapanese) != tc.pair {
			t.Errorf("photo, %s and %s: %s", tc.src, tc.tgt, p)
		}
	}
}

func TestTranslateHandler_NameFormRuleInThePrompt(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	mock := newRecordingMock(t, openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"私の名前はマイケル・ジャクソンです。"}`), openAITextResponse("My name is Michael Jackson."))
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(`{"text":"My name is Michael Jackson.","languages":[{"id":"en","label":"English"},{"id":"ja","label":"Japanese"}]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "マイケル・ジャクソン") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(mock.inputs) != 2 || !strings.Contains(mock.inputs[0].Input, nameInJapanese) || strings.Contains(mock.inputs[1].Input, nameInJapanese) {
		t.Errorf("prompts=%+v", mock.inputs)
	}
}

// A name whose reading does not give its usual spelling is left to OpenAI: one in katakana, and a
// Chinese or Korean family name alone. The names around it keep their placeholders.
func TestExtractProperNouns_ForeignNames(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"マイケル・ジャクソンが好きです。", nil}, {"アメリカから来ました。", nil}, {"ニューヨークとバンコクに行きます。", nil},
		{"王さんと李さんが来ます。", nil}, {"キムさんと金さんを待っています。", nil},
		{"田中さんとジャクソンさんがバンコクから東京に来ます。", []string{"田中", "東京"}},
		{"有田シンです", []string{"有田シン"}}, {"呉に行きたい。", []string{"呉"}}, {"林さんはいますか。", []string{"林"}},
	} {
		entries, err := extractAllProperNouns(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range entries {
			got = append(got, e.Surface)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.text, got, tc.want)
		}
	}
}

// The rule for foreign names is in a prompt only when the input may be Japanese.
func TestFromJapaneseRule(t *testing.T) {
	for _, tc := range []struct {
		src, tgt string
		want     bool
	}{{"ja", "en", true}, {"ja", "ko", true}, {"en", "ja", false}, {"en", "th", false}} {
		src, _ := lookupLanguage(tc.src)
		tgt, _ := lookupLanguage(tc.tgt)
		if p := translatePrompt(src, tgt, "x"); strings.Contains(p, foreignNameFromJapanese) != tc.want {
			t.Errorf("%s → %s: %s", tc.src, tc.tgt, p)
		}
	}
}
