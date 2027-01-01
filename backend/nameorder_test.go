package main

import (
	"net/http"
	"net/http/httptest"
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
		{"en", "ja", nameOrderJapanese, nameOrderJapaneseBack}, {"th", "ja", nameOrderJapanese, nameOrderJapaneseBack},
		{"ko", "ja", nameOrderJapanese, nameOrderKeep}, {"zh-CN", "ja", nameOrderJapanese, nameOrderKeep},
		{"en", "ko", nameOrderKeep, nameOrderKeep}, {"en", "th", nameOrderKeep, nameOrderKeep},
		{"zh-CN", "en", nameOrderKeep, nameOrderKeep},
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
			for _, rule := range []string{nameOrderSwap, nameOrderKeep, nameOrderJapanese} {
				if want := rule == nameOrderRule(tc.src, tc.tgt) || rule == nameOrderRule(tc.tgt, tc.src); strings.Contains(pair, rule) != want {
					t.Errorf("%s and %s: rule %q, want %v: %s", tc.src, tc.tgt, rule, want, pair)
				}
			}
		}
	}
}

// The family name goes first only in Japanese: アリタ シン once came out in Korean and Thai too. And no
// foreign name is given as an example to swap.
func TestNameOrderJapanese_OnlyIntoJapanese(t *testing.T) {
	langs := []string{"ja", "en", "zh-CN", "zh-TW", "ko", "th", "vi"}
	for _, s := range langs {
		for _, d := range langs {
			if s == d {
				continue
			}
			src, _ := lookupLanguage(s)
			tgt, _ := lookupLanguage(d)
			if p := translatePrompt(src, tgt, "x"); strings.Contains(p, nameOrderJapanese) != (d == "ja") || strings.Contains(p, "アリタ") != (d == "ja") {
				t.Errorf("%s → %s: %s", s, d, p)
			}
			if p := photoPrompt(src, tgt); strings.Contains(p, nameOrderJapanese) != (s == "ja" || d == "ja") {
				t.Errorf("photo, %s and %s: %s", s, d, p)
			}
		}
	}
	for _, want := range []string{"Michael Jackson → マイケル・ジャクソン", "Emily Tanaka → エミリー・タナカ", "you are not sure"} {
		if !strings.Contains(nameOrderJapanese, want) {
			t.Errorf("the rule does not have %q", want)
		}
	}
}

// A name the dictionary does not know reaches OpenAI as it is, with the rule for the order.
func TestTranslateHandler_NameOrderRuleInThePrompts(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, tc := range []struct{ text, source, target, rule, back string }{
		{"わたしのなまえはありたしんです", "ja", "en", nameOrderSwap, nameOrderBack},
		{"my name is shin arita", "en", "ja", nameOrderJapanese, nameOrderJapaneseBack},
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
