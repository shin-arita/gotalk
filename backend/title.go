package main

import (
	"regexp"
	"strings"
)

// What a translation shows about a person: the Japanese titles さん, 様, くん and ちゃん, and the words
// by which a Thai speaker tells their own gender (docs/proper-noun-protection.md 11).

const (
	japaneseTitleNever = "Never write a Japanese title (さん, 様, くん, ちゃん) the way it sounds (such as -san, -sama, -kun, -chan), also after a placeholder. "
	japaneseTitleDrop  = japaneseTitleNever + "After a person's name, leave it out (example: 山田花子さん → Hanako Yamada), and do not guess Mr. or Ms."
	japaneseTitleThai  = japaneseTitleNever + "After a person's name, write คุณ before the name instead."
	japaneseTitleKo    = japaneseTitleNever + "After a person's name, write 씨 after the name instead."

	// thaiSpeaker is for a translation into Thai. OpenAI writes the words of a woman without it.
	thaiSpeaker = "The gender of the speaker is not known, so the Thai must not tell it: do not use ค่ะ, คะ, ครับ, ดิฉัน or ผม for the speaker. Stay polite with words that anyone can say (such as ขอ, กรุณา, ช่วย, ขอบคุณ), and leave the word for \"I\" out where Thai does not need it. " +
		"Only when the input itself tells that the speaker is a man or a woman, use the words for that gender."
)

// personRule returns the rules above for translating from src into tgt, with a space before each, or
// nothing.
func personRule(src, tgt LangInfo) string {
	rule := ""
	if src.ID == "ja" {
		switch tgt.ID {
		case "th":
			rule += " " + japaneseTitleThai
		case "ko":
			rule += " " + japaneseTitleKo
		default:
			rule += " " + japaneseTitleDrop
		}
	}
	if tgt.ID == "th" {
		rule += " " + thaiSpeaker
	}
	return rule
}

// pairPersonRule is the rule when OpenAI determines which of the two languages is the source.
func pairPersonRule(a, b LangInfo) string {
	rule := ""
	for _, d := range [][2]LangInfo{{a, b}, {b, a}} {
		if r := personRule(d[0], d[1]); r != "" {
			rule += " When the target language is " + d[1].ID + ":" + r
		}
	}
	return rule
}

// writtenTitle is a Japanese title written by its sound after a name. source finds the title in the
// Japanese text, and name finds what else may have the same sound there: a part of a name in katakana
// (キム・ジサン → Kim Ji-san), or a mountain (富士山 → Fuji-san).
type writtenTitle struct{ source, name, written *regexp.Regexp }

var writtenTitles = []writtenTitle{
	newWrittenTitle("san", `さん`, `サン|\p{Han}山(?:[^\p{Han}さ]|$)`),
	newWrittenTitle("sama", `様|さま`, `サマ`),
	newWrittenTitle("kun", `くん|君`, `クン`),
	newWrittenTitle("chan", `ちゃん`, `チャン`),
}

func newWrittenTitle(romaji, source, name string) writtenTitle {
	return writtenTitle{
		regexp.MustCompile(source),
		regexp.MustCompile(name),
		// a hyphen, or the one that does not break the line
		regexp.MustCompile(`(\p{L})[-\x{2010}\x{2011}]` + romaji + `([^\p{L}\p{M}\p{N}]|$)`),
	}
}

// dropJapaneseTitles removes -san and the like after a name from translated, a translation of source
// from src. OpenAI is asked not to write them (japaneseTitleNever), but may do so now and then.
func dropJapaneseTitles(src LangInfo, source, translated string) string {
	if src.ID != "ja" || !strings.ContainsAny(translated, "-\u2010\u2011") {
		return translated
	}
	for _, t := range writtenTitles {
		if t.source.MatchString(source) && !t.name.MatchString(source) {
			translated = t.written.ReplaceAllString(translated, "$1$2")
		}
	}
	return translated
}
