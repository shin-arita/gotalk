package main

import "github.com/ikawaha/kagome/v2/tokenizer"

// The order of a person's name (docs/proper-noun-protection.md 11). It is the one usual in the target
// language. A Japanese full name is given name first in English and Thai (田中太郎 → Taro Tanaka) and
// family name first in the others (Shin Arita → アリタ シン). A Western name keeps its order in every
// language, and so does a name whose family name cannot be told from its given name.

// givenNameFirst has the supported languages that put the given name first.
var givenNameFirst = map[string]bool{"en": true, "th": true}

const (
	nameOrderKeep = "Keep the parts of a person's name in the same order as in the input. Do NOT swap the family name and the given name."
	// nameOrderSwap is for a language that puts the given name first.
	nameOrderSwap = "A Japanese person's full name is said family name first. Write it given name first (examples: 田中太郎 → Taro Tanaka, タナカ タロウ → Taro Tanaka). " +
		"If you cannot tell which part is the family name, or the name is not a Japanese one, keep the order of the input."
	// nameOrderFamilyFirst is for a language that puts the family name first. A Western name keeps its
	// order there too.
	nameOrderFamilyFirst = "If a person's name is clearly from a country that puts the family name first (Japan, China, Korea or Vietnam: the family name and the given name are both from there), write the family name first, also when the name stays in Latin letters (examples: My name is Shin Arita → 제 이름은 Arita Shin입니다, Tôi tên là Arita Shin, 我叫Arita Shin). " +
		"Keep the parts of any other name in the same order as in the input, also when only one part is from such a country or you are not sure (examples: Michael Jackson, Emily Tanaka)."
	nameOrderBack = "Write a Japanese person's full name family name first (example: Taro Tanaka → 田中太郎). Keep the order of any other name."
)

// nameOrderRule is the rule for translating from srcID into tgtID: the order is the one of the target
// language, so there is something to do only when the two languages differ in it.
func nameOrderRule(srcID, tgtID string) string {
	switch {
	case givenNameFirst[srcID] == givenNameFirst[tgtID]:
		return nameOrderKeep
	case givenNameFirst[tgtID]:
		return nameOrderSwap
	default:
		return nameOrderFamilyFirst
	}
}

// backNameOrderRule is the rule for translating the result of srcID → tgtID back into srcID.
func backNameOrderRule(srcID, tgtID string) string {
	if srcID == "ja" && givenNameFirst[tgtID] {
		return nameOrderBack
	}
	return nameOrderRule(tgtID, srcID)
}

// pairNameOrderRule is the rule when OpenAI determines which of the two languages is the source.
func pairNameOrderRule(a, b string) string {
	intoA, intoB := nameOrderRule(b, a), nameOrderRule(a, b)
	if intoA == intoB {
		return intoA
	}
	return "When the target language is " + a + ": " + intoA + " When the target language is " + b + ": " + intoB
}

const (
	properNounRule = "Proper nouns that DO appear in the input must NOT be semantically translated; keep the original form or romanize phonetically."
	// nameInJapanese makes a name readable, and readable aloud, to a Japanese listener.
	nameInJapanese = "Exception, when the target language is ja: write a person's name in katakana as it is pronounced, with ・ between the parts of a foreign name and a space between the parts of a Japanese name, and translate the rest of the sentence as usual (examples: My name is Michael Jackson → 私の名前はマイケル・ジャクソンです, My name is Shin Arita → 私の名前はアリタ シンです). " +
		"Keep a name written in Chinese characters as it is, and never guess the Chinese characters of a name. This is only for people: keep the usual form of company, brand and product names."
)

// foreignNameFromJapanese gives a name written in katakana its usual spelling again.
const foreignNameFromJapanese = "When the input is Japanese, write a foreign name, place or brand that is in katakana, and a Chinese or Korean family name, the way it is usually written in the target language, not letter by letter (examples in English: マイケル・ジャクソン → Michael Jackson, バンコク → Bangkok, 王さん → Mr. or Ms. Wang). Never leave katakana in the translation."

// fromJapaneseRule returns foreignNameFromJapanese when one of the source languages is Japanese, with
// a space before it, or nothing.
func fromJapaneseRule(sources ...LangInfo) string {
	for _, src := range sources {
		if src.ID == "ja" {
			return " " + foreignNameFromJapanese
		}
	}
	return ""
}

// nameFormRule returns the exception for names when one of the target languages is Japanese, with a
// space before it, or nothing.
func nameFormRule(targets ...LangInfo) string {
	for _, tgt := range targets {
		if tgt.ID == "ja" {
			return " " + nameInJapanese
		}
	}
	return ""
}

// jaPronouns are the words for the speaker, as in 私の名前は.
var jaPronouns = map[string]bool{
	"私": true, "わたし": true, "わたくし": true, "あたし": true, "僕": true, "ぼく": true, "俺": true, "おれ": true, "自分": true,
}

// isNameKind reports whether the token is a person's name of the kind 姓 or 名.
func isNameKind(features []string, kind string) bool {
	return len(features) >= 4 && isProperNounFeatures(features) && features[2] == "人名" && features[3] == kind
}

// givenNameMayContinue reports whether the word after the given name may be the rest of it: one
// character that the dictionary reads as a noun of its own (佐藤陽葵: 陽 is a name and 葵 a noun).
func givenNameMayContinue(tokens []tokenizer.Token, next int) bool {
	if next >= len(tokens) {
		return false
	}
	f := tokens[next].Features()
	return len([]rune(tokens[next].Surface)) == 1 && len(f) >= 2 && f[0] == "名詞" && f[1] != "接尾"
}

// isIntroducedFullName reports whether tokens i and i+1 are the family name and the given name of a
// speaker who introduces themself, when the dictionary does not know the given name (有田新: 有田 is a
// place and 新 a suffix there). The words around the name must leave no other reading, so that
// 福岡大学 or 博多駅 is never taken for a name.
func isIntroducedFullName(tokens []tokenizer.Token, i int) bool {
	surface := func(j int) string {
		if j < 0 || j >= len(tokens) {
			return ""
		}
		return tokens[j].Surface
	}
	if i+1 >= len(tokens) {
		return false
	}
	family, given := tokens[i].Features(), tokens[i+1].Features()
	if !isNameKind(family, "姓") && propNounTypeFromFeatures(family) != propNounPlace {
		return false
	}
	// さん and 様 are 接尾・人名, 市 and 県 are 接尾・地域
	if len(given) < 3 || given[0] != "名詞" || (given[1] == "接尾" && given[2] != "一般") || given[1] == "数" {
		return false
	}
	if _, ok := tokenReading(given); !ok {
		return false
	}

	j := i - 1 // the word before the name, without a pause
	if surface(j) == "、" || surface(j) == " " || surface(j) == "　" {
		j--
	}
	topic := surface(j) == "は"
	myName := topic && surface(j-1) == "名前" && surface(j-2) == "の" && jaPronouns[surface(j-3)]
	self := topic && jaPronouns[surface(j-1)]

	switch surface(i + 2) {
	case "です", "。", "、", " ", "　", "":
		return myName
	case "と":
		called := surface(i+3) == "申し" || surface(i+3) == "もうし" || surface(i+3) == "いい" || surface(i+3) == "言い"
		return called && (myName || self)
	}
	return false
}
