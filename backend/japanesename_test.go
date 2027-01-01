package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKatakanaFullName(t *testing.T) {
	for _, tc := range []struct{ text, en, ko string }{
		{"私の名前はアリタ シンです。", "私の名前はShin Aritaです。", "私の名前はArita Shinです。"},
		{"タナカ　タロウさんを待っています", "Taro Tanakaさんを待っています", "Tanaka Taroさんを待っています"},
		{"ヤマダ ハナコとアリタ シンとヤマダ ハナコ", "Hanako YamadaとShin AritaとHanako Yamada", "Yamada HanakoとArita ShinとYamada Hanako"},
		// left to OpenAI: a foreign name, given name first, either order possible, one word, three words
		{"マイケル・ジャクソンです", "", ""},
		{"マイケル ジャクソンです", "", ""},
		{"シン アリタです", "", ""},
		{"アンナ マリです", "", ""},
		{"キム ユナです", "", ""},
		{"リン メイです", "", ""},
		{"アリタです", "", ""},
		{"アリタ シン タロウです", "", ""},
		{"アイス コーヒーをください", "", ""},
		{"ホテル ロビーで", "", ""},
	} {
		entries, err := extractAllProperNouns(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		if tc.en == "" {
			tc.en, tc.ko = tc.text, tc.text
		}
		raw := replacePlaceholders(tc.text, entries)
		for lang, want := range map[string]string{"en": tc.en, "th": tc.en, "ko": tc.ko, "ja": tc.text} {
			if got := restoreForLang(raw, entries, lang); got != want {
				t.Errorf("%s into %s: %q, want %q", tc.text, lang, got, want)
			}
		}
	}
}

func TestFamilyNameFirst(t *testing.T) {
	for _, tc := range []struct{ src, tgt, source, translated, want string }{
		{"en", "ja", "I have a reservation under the name Taro Tanaka.", "タロウ タナカという名前で予約しています。", "タナカ タロウという名前で予約しています。"},
		{"en", "ja", "I am Taro Tanaka.", "タロー・タナカです。", "タナカ タローです。"},
		{"en", "ja", "I am Taro Tanaka.", "タナカ タロウです。", "タナカ タロウです。"},
		{"en", "ja", "my name is shin arita", "私の名前はシン アリタです", "私の名前はアリタ シンです"},
		{"en", "ja", "Shin Arita and Hanako Yamada", "シン アリタとハナコ ヤマダ", "アリタ シンとヤマダ ハナコ"},
		{"en", "ko", "My name is Shin Arita.", "제 이름은 Shin Arita입니다.", "제 이름은 Arita Shin입니다."},
		{"en", "zh-CN", "My name is Shin Arita.", "我叫Shin Arita。", "我叫Arita Shin。"},
		{"th", "vi", "ฉันชื่อ Shin Arita", "Tên tôi là Shin Arita.", "Tên tôi là Arita Shin."},
		// said family name first, Western, only one part Japanese, or usual in the West too
		{"en", "ja", "My name is Arita Shin.", "私の名前はアリタ シンです。", "私の名前はアリタ シンです。"},
		{"en", "ja", "My name is Michael Jackson.", "私の名前はマイケル・ジャクソンです。", "私の名前はマイケル・ジャクソンです。"},
		{"en", "ja", "This is Emily Tanaka.", "エミリー・タナカです。", "エミリー・タナカです。"},
		{"en", "ja", "This is Karen Tanaka.", "カレン・タナカです。", "カレン・タナカです。"},
		// languages with the same order, or given name first
		{"en", "th", "My name is Shin Arita.", "ฉันชื่อ Shin Arita", "ฉันชื่อ Shin Arita"},
		{"ko", "ja", "Shin Arita", "シン アリタ", "シン アリタ"},
	} {
		got := familyNameFirst(LangInfo{ID: tc.src}, LangInfo{ID: tc.tgt}, tc.source, tc.translated)
		if got != tc.want {
			t.Errorf("%s → %s %q: %q, want %q", tc.src, tc.tgt, tc.source, got, tc.want)
		}
	}
}

func TestExtractLatinFullNames(t *testing.T) {
	for _, tc := range []struct{ text, ja, ko string }{
		{"I have a reservation under the name Taro Tanaka.", "I have a reservation under the name タナカ タロウ.", "I have a reservation under the name Tanaka Taro."},
		{"my name is shin arita", "my name is アリタ シン", "my name is Arita Shin"},
		{"Call Yuki Nakamura, Kenichi Sato and Keiko Inoue.", "Call ナカムラ ユキ, サトウ ケンイチ and イノウエ ケイコ.", "Call Nakamura Yuki, Sato Kenichi and Inoue Keiko."},
		{"Shohei Ohtani, Kenji Suzuki and Yoko Ono", "オオタニ ショウヘイ, スズキ ケンジ and オノ ヨウコ", "Ohtani Shohei, Suzuki Kenji and Ono Yoko"},
		{"My name is Yuuki Nakamura, and this is Kouji Satou.", "My name is ナカムラ ユウキ, and this is サトウ コウジ.", "My name is Nakamura Yuuki, and this is Satou Kouji."},
		{"Mr. Taro Tanaka's bag", "Mr. タナカ タロウ's bag", "Mr. Tanaka Taro's bag"},
		{"Taro  Tanaka and Taro Tanaka", "タナカ タロウ and タナカ タロウ", "Tanaka Taro and Tanaka Taro"},
		// left to OpenAI
		{"My name is Arita Shin.", "", ""},
		{"My name is Michael Jackson.", "", ""},
		{"This is Emily Tanaka and Karen Tanaka.", "", ""},
		{"Kim Min-jun and Mina Kim", "", ""},
		{"Taro, Tanaka", "", ""},
		{"Does this train go to Shin Osaka or Shin Yokohama?", "", ""},
		{"Take Ueno Exit. Go Ono. To Osaka! Do Kyoto and Nara.", "", ""},
		{"Take the Hikari Osaka train. The Aoi Matsuri is in May.", "", ""},
		{"Is Minami Ota far? One Mai Tai, please. I drive a Toyota Suzuki.", "", ""},
		{"call taro tanaka", "", ""},
		{"Please call Taro Tanaka and Taro Tanaka-Smith.", "", ""},
		{"I am taro suzuki", "I am スズキ タロウ", "I am Suzuki Taro"},
		{"Can I go to Osaka on the same day in May?", "", ""},
		{"I am so happy to see you here. Do you have a menu in Japanese?", "", ""},
	} {
		if tc.ja == "" {
			tc.ja, tc.ko = tc.text, tc.text
		}
		for lang, want := range map[string]string{"ja": tc.ja, "ko": tc.ko, "zh-CN": tc.ko, "vi": tc.ko} {
			entries := extractLatinFullNames(tc.text, "en", lang)
			raw := replacePlaceholders(tc.text, entries)
			if got := restoreForLang(raw, entries, lang); got != want {
				t.Errorf("%s into %s: %q, want %q", tc.text, lang, got, want)
			}
			if got := restoreWithRomanized(raw, entries, lang); got != want {
				t.Errorf("%s into %s, read aloud: %q, want %q", tc.text, lang, got, want)
			}
			if got := restoreForLang(raw, entries, "en"); got != tc.text {
				t.Errorf("%s back: %q", tc.text, got)
			}
		}
	}
}

// Typed and spoken English with a Japanese name, into languages that put the family name first.
func TestEnglishToFamilyNameFirst(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const text = "My name is Shin Arita."
	const back = "My name is __GT_PROPN_000__."
	for _, tc := range []struct {
		lang, want string
		replies    []string
	}{
		{"ja", "私の名前はアリタ シンです。", []string{"私の名前は__GT_PROPN_000__です。", back}},
		{"ko", "제 이름은 Arita Shin입니다.", []string{"제 이름은 __GT_PROPN_000__입니다.", back}},
		// only the name came back: translated again
		{"ja", "私の名前はアリタ シンです。", []string{"__GT_PROPN_000__", "私の名前は__GT_PROPN_000__です。", back}},
	} {
		replies := make([]string, len(tc.replies))
		for i, r := range tc.replies {
			replies[i] = openAITextResponse(r)
		}
		check := func(name string, rec *httptest.ResponseRecorder, mock *recordingMock) {
			var res TranslateResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &res); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("%s: status=%d body=%s", name, rec.Code, rec.Body.String())
			}
			if res.SourceLanguage != "en" || res.TargetLanguage != tc.lang || res.TranslatedText != tc.want || res.TtsText != tc.want || res.BackTranslation != text {
				t.Errorf("%s: %+v", name, res)
			}
			if len(mock.inputs) != len(replies) || strings.Contains(mock.inputs[0].Input, "Text: \"My name is Shin Arita") {
				t.Errorf("%s: calls=%d prompt=%s", name, len(mock.inputs), mock.inputs[0].Input)
			}
		}
		mock := newRecordingMock(t, replies...)
		check("typed", postJSON(translateHandler, "/api/translate", `{"text":"`+text+`","languages":[{"id":"`+tc.lang+`"},{"id":"en"}]}`), mock)

		mock = newRecordingMock(t, replies...)
		req, err := buildInterpretRequestWithTranscript(testRecording, `{"id":"en"}`, `{"id":"`+tc.lang+`"}`, "en", text)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		interpretHandler(rec, req)
		check("spoken", rec, mock)
	}
}

// Without placeholders (Vietnamese is written in Latin letters too), the order is put right afterwards.
func TestEnglishToVietnamese_FamilyNameFirst(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	mock := newRecordingMock(t, openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"vi","translatedText":"Tên tôi là Shin Arita."}`), openAITextResponse("My name is Shin Arita."))
	rec := postJSON(translateHandler, "/api/translate", `{"text":"My name is Shin Arita.","languages":[{"id":"vi"},{"id":"en"}]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"translatedText":"Tên tôi là Arita Shin."`) || len(mock.inputs) != 2 {
		t.Errorf("status=%d calls=%d body=%s", rec.Code, len(mock.inputs), rec.Body.String())
	}
}

// A text that is not plainly English goes to OpenAI as it is, which determines its language.
func TestLatinNameInAnotherLanguage(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, text := range []string{"Je connais Taro Tanaka.", "Ich bin Taro Tanaka.", "Me llamo Taro Tanaka.", "Mi chiamo Taro Tanaka."} {
		mock := newRecordingMock(t, openAITextResponse(`{"sourceLanguage":"unknown","targetLanguage":"","translatedText":""}`))
		rec := postJSON(translateHandler, "/api/translate", `{"text":"`+text+`","languages":[{"id":"ja"},{"id":"en"}]}`)
		assertErrorCode(t, rec, http.StatusUnprocessableEntity, codeLanguageMismatch)
		if len(mock.inputs) != 1 || !strings.Contains(mock.inputs[0].Input, text) {
			t.Errorf("%s: calls=%d", text, len(mock.inputs))
		}
	}
	// only the name: no placeholder, but the order is put right
	newRecordingMock(t, openAITextResponse(`{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"タロウ・タナカ"}`), openAITextResponse("Taro Tanaka"))
	rec := postJSON(translateHandler, "/api/translate", `{"text":"Taro Tanaka","languages":[{"id":"ja"},{"id":"en"}]}`)
	if !strings.Contains(rec.Body.String(), `"translatedText":"タナカ タロウ"`) {
		t.Errorf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// A translation that left a part of the text out is made again, also with a placeholder in it.
func TestProtected_PartLeftOut(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	const text = "My name is Taro Tanaka and I need a taxi to the airport."
	part := []string{openAITextResponse("私は__GT_PROPN_000__です。"), openAITextResponse("My name is __GT_PROPN_000__.")}
	for _, tc := range []struct {
		name, want string
		replies    []string
		calls      int
	}{
		{"whole the second time", "私は__で、タクシーが要ります。", append(part[:2:2], openAITextResponse("私は__GT_PROPN_000__で、タクシーが要ります。"), openAITextResponse("My name is __GT_PROPN_000__ and I need a taxi.")), 4},
		{"no name the second time: the first is used", "私は__です。", append(part[:2:2], openAITextResponse("タクシーが要ります。")), 3},
	} {
		mock := newRecordingMock(t, tc.replies...)
		rec := postJSON(translateHandler, "/api/translate", `{"text":"`+text+`","languages":[{"id":"ja"},{"id":"en"}]}`)
		want := strings.Replace(tc.want, "__", "タナカ タロウ", 1)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"translatedText":"`+want+`"`) || len(mock.inputs) != tc.calls {
			t.Errorf("%s: status=%d calls=%d body=%s", tc.name, rec.Code, len(mock.inputs), rec.Body.String())
		}
	}
}
