package main

import (
	"strings"
	"testing"
)

// A name written by its sound keeps that sound, in the order of the target language.
func TestSpokenNames(t *testing.T) {
	for _, tc := range []struct{ text, en, ko string }{
		// what a transcription may write for ありたしん
		{"こんにちは、私の名前はアリタシンです。", "こんにちは、私の名前はShin Aritaです。", "こんにちは、私の名前はArita Shinです。"},
		{"私の名前はアリタ・シンです", "私の名前はShin Aritaです", "私の名前はArita Shinです"},
		{"わたしのなまえはありたしんです", "わたしのなまえはShin Aritaです", "わたしのなまえはArita Shinです"},
		{"私の名前はありた しんです。駅はどこですか", "私の名前はShin Aritaです。駅はどこですか", "私の名前はArita Shinです。駅はどこですか"},
		{"私はありたしんと申します", "私はShin Aritaと申します", "私はArita Shinと申します"},
		// other names
		{"ヤマダハナコさんとタナカさんを待っています", "Hanako YamadaさんとTanakaさんを待っています", "Yamada HanakoさんとTanakaさんを待っています"},
		{"モリさんとモリタさん", "モリさんとMoritaさん", "モリさんとMoritaさん"},
		{"私の名前はサトウ ヒナタです", "私の名前はHinata Satoです", "私の名前はSato Hinataです"},
		{"コウノユウコと申します", "Yuko Konoと申します", "Kono Yukoと申します"},
		// left to OpenAI: foreign names, other words, and a name that can be split in two ways
		{"キムさんとジャクソンさんとマリリンさん", "", ""},
		{"エミリー タナカさんとマイケル・タナカさん", "", ""},
		{"マイケルジャクソンです", "", ""},
		{"私の名前はマイケル ジャクソンです", "", ""},
		{"私の名前はエマ ワトソンです", "", ""},
		{"車はホンダ シビックです", "", ""},
		{"シイタケです。サイレンですか。マツモトキヨシですか。", "", ""},
		{"クリスタルです。ナツミカンです。", "", ""},
		{"私はさむいです", "", ""},
		{"名前はなんですか", "", ""},
		{"私はとてもうれしいです", "", ""},
		{"私はまだひとりです", "", ""},
		{"私はけいけんです", "", ""},
	} {
		if tc.en == "" {
			tc.en, tc.ko = tc.text, tc.text
		}
		entries, err := extractAllProperNouns(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		raw := replacePlaceholders(tc.text, entries)
		for lang, want := range map[string]string{"en": tc.en, "th": tc.en, "ko": tc.ko, "zh-CN": tc.ko, "ja": tc.text} {
			if got := restoreForLang(raw, entries, lang); got != want {
				t.Errorf("%s into %s: %q, want %q", tc.text, lang, got, want)
			}
		}
	}
}

// Chinese characters lose the reading of a name, so the Japanese hint asks for katakana.
func TestTranscribePrompt_JapaneseNamesInKatakana(t *testing.T) {
	if p := transcribePrompts["ja"]; !strings.Contains(p, "日本人の名前は、漢字を当てずに、聞こえたとおりのカタカナで") || strings.Contains(p, "人名") {
		t.Errorf("prompt=%q", p)
	}
}
