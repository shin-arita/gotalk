package main

import "testing"

func TestDropBrokenRunes(t *testing.T) {
	for in, want := range map[string]string{
		"ขอบคุณมาก\U0004e880":        "ขอบคุณมาก",
		"a\uFFFDb\uE000c":            "abc",
		"𠮷野家 👨‍👩‍👧 \U0001FAE8 é ค่ะ": "𠮷野家 👨‍👩‍👧 \U0001FAE8 é ค่ะ",
	} {
		if got := dropBrokenRunes(in); got != want {
			t.Errorf("dropBrokenRunes(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNeutralThai(t *testing.T) {
	th := LangInfo{ID: "th"}
	for _, c := range []struct{ source, in, want string }{
		{"すみません、駅はどこですか", "ขอโทษค่ะ สถานีอยู่ที่ไหนคะ", "ขอโทษ สถานีอยู่ที่ไหน"},
		{"すみません、駅はどこですか", "ขอโทษครับ สถานีอยู่ที่ไหนครับ?", "ขอโทษ สถานีอยู่ที่ไหน?"},
		{"ありがとうございます", "ขอบคุณนะคะ", "ขอบคุณนะ"},
		{"手伝ってくれてありがとう", "ขอบคุณค่ะสำหรับความช่วยเหลือ", "ขอบคุณสำหรับความช่วยเหลือ"},
		{"ありがとう", "ขอบคุณ (ครับ/ค่ะ)", "ขอบคุณ"},
		{"点数は何点ですか", "ได้คะแนนเท่าไหร่คะ", "ได้คะแนนเท่าไหร่"},
		{"髪を切りたい", "ดิฉันอยากตัดผมค่ะ", "ฉันอยากตัดผม"},
		{"はい", "ค่ะ", "ค่ะ"},
		{"俺は日本から来た", "ผมมาจากญี่ปุ่นครับ", "ผมมาจากญี่ปุ่นครับ"},
		{"I am a woman", "ฉันเป็นผู้หญิงค่ะ", "ฉันเป็นผู้หญิงค่ะ"},
		{"「ครับ」はどういう意味ですか", "ครับ แปลว่าอะไร", "ครับ แปลว่าอะไร"},
	} {
		if got := neutralThai(th, c.source, c.in); got != c.want {
			t.Errorf("neutralThai(%q, %q) = %q, want %q", c.source, c.in, got, c.want)
		}
	}
	if got := neutralThai(LangInfo{ID: "ja"}, "a", "ค่ะ x"); got != "ค่ะ x" {
		t.Errorf("another target language was changed: %q", got)
	}
}

// 日本 must not become Nippon, nor 中国 Chugoku: OpenAI knows the usual names.
func TestExtractProperNouns_LeavesCountriesToOpenAI(t *testing.T) {
	for _, text := range []string{"私は日本から来ました", "中国と韓国に行きました", "南アフリカは遠いです", "香港と北京と上海に行きました"} {
		entries, err := extractProperNouns(text)
		if err != nil || len(entries) != 0 {
			t.Errorf("%s: entries=%v err=%v, want none", text, entries, err)
		}
	}
	entries, err := extractProperNouns("日本の東京と日本橋に行きます")
	if err != nil || len(entries) != 2 || entries[0].Surface != "東京" || entries[1].Surface != "日本橋" {
		t.Errorf("places in Japan: entries=%v err=%v", entries, err)
	}
}
