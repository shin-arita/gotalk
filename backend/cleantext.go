package main

import (
	"regexp"
	"strings"
	"unicode"
)

// What OpenAI writes in a translation now and then although it is asked not to, or should never write.

// dropBrokenRunes removes characters that no language uses: gpt-6-luna ended ขอบคุณมาก with U+4E880,
// which shows as a box. New emoji are in the planes that stay.
func dropBrokenRunes(s string) string {
	return strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || (r >= 0x40000 && r <= 0xDFFFF) || unicode.Is(unicode.Co, r) {
			return -1
		}
		return r
	}, s)
}

var (
	// thaiParticleRe finds the polite words at the end of a phrase that tell the gender of the speaker.
	// คะ also begins other words (คะแนน), so it must be the end of a word.
	thaiParticleRe = regexp.MustCompile(`[ /]*(?:ค่ะ|ครับ|คะ([^\p{L}\p{M}]|$))`)
	// speakerGenderRe finds words by which the speaker may have told their gender.
	speakerGenderRe = regexp.MustCompile(`(?i)俺|僕|おれ|ぼく|オレ|ボク|あたし|わし|男|女|남자|여자|\b(?:man|woman|male|female|boy|girl|wife|husband|mother|father|đàn ông|phụ nữ)\b`)
)

// neutralThai removes from translated, a Thai translation of source, the words by which a speaker tells
// their gender (thaiSpeaker asks for it, but 2 of 3 translations of すみません、駅はどこですか had ค่ะ).
// ผม stays, because it also means hair.
func neutralThai(tgt LangInfo, source, translated string) string {
	if tgt.ID != "th" || speakerGenderRe.MatchString(source) || strings.ContainsFunc(source, func(r rune) bool { return unicode.Is(unicode.Thai, r) }) {
		return translated
	}
	neutral := thaiParticleRe.ReplaceAllString(translated, "$1")
	neutral = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(neutral, "()", ""), "ดิฉัน", "ฉัน"))
	if lettersOnly(neutral) == "" {
		return translated // はい → ค่ะ
	}
	return neutral
}
