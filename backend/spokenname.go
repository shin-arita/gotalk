package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ikawaha/kagome/v2/tokenizer"
)

// Japanese names written by their sound without a space (docs/proper-noun-protection.md 12): アリタシン
// and ありたしん. The transcription is asked to write names so (transcribePrompts), because its Chinese
// characters are a guess that loses the reading (ありたしん → 有田真 → Makoto Arita). Katakana and hiragana
// are used for many other words too, so a name needs words around it that are said with one.

const (
	namePronouns  = `(?:私|わたくし|わたし|あたし|僕|ぼく|俺|おれ|自分)`
	nameEndings   = `(?:です|でした|と(?:申|もう)し|と(?:言|い)い)`
	hiraganaName  = `([ぁ-ゖ]+?(?:[ 　][ぁ-ゖ]+?)?)`
	nameHonorific = `(?:さん|さま|様|氏|くん|君|ちゃん|先生)`
)

var (
	// katakanaNameRe finds a word in katakana that may be a name.
	katakanaNameRe = regexp.MustCompile(`([ァ-ヺー]+)(` + nameHonorific + `|` + nameEndings + `)`)
	// hiraganaNameRe finds a name in hiragana after 名前は, or before と申します. 3 in 100 other words could be
	// split into two names too (けいけん → ケイ ケン), so 私は is not enough.
	hiraganaNameRe = regexp.MustCompile(`(?:名前|なまえ)は[、 　]?` + hiraganaName + nameEndings + `|` + namePronouns + `は[、 　]?` + hiraganaName + `と(?:申|もう)し`)
	// myNameRe finds two words in katakana that the speaker says are their own name.
	myNameRe = regexp.MustCompile(`(?:` + namePronouns + `の(?:名前|なまえ)は|` + namePronouns + `は)[、 　]?([ァ-ヺ]+)([ 　])([ァ-ヺ]+)(` + nameEndings + `)`)
)

// splitJapaneseName returns the family name and the given name of a full name in katakana without a
// space. ok is false when the dictionary does not have both, or when another split is nearly as likely.
func splitJapaneseName(word string) (family, given string, ok bool) {
	n := japaneseNames()
	r := []rune(word)
	best, second := 0, 0
	for i := 2; i+2 <= len(r); i++ { // names of one character would match too many words
		f, g := string(r[:i]), string(r[i:])
		count := n.family.counts[f] * n.given.counts[g]
		if !clearOrder(n.family.counts[f], n.given.counts[g], n.family.counts[g], n.given.counts[f]) {
			continue
		}
		if count > best {
			best, second, family, given = count, best, f, g
		} else {
			second = max(second, count)
		}
	}
	if best <= 2*second || n.family.counts[word] > 0 || n.given.counts[word] > 0 || isDictionaryWord(word) {
		return "", "", false
	}
	return family, given, true
}

// isDictionaryWord reports whether the dictionary has the whole word (マリリン, シイタケ).
func isDictionaryWord(word string) bool {
	t, err := getTokenizer()
	if err != nil {
		return true
	}
	tokens := t.Tokenize(word)
	return len(tokens) == 1 && tokens[0].Class == tokenizer.KNOWN
}

// spokenNames returns the names in text that are written by their sound and are not in the form of
// katakanaFullNames. given is empty for a family name alone (タナカさん).
func spokenNames(text string) []katakanaFullName {
	var names []katakanaFullName
	for _, m := range katakanaNameRe.FindAllStringSubmatchIndex(text, -1) {
		word, after := text[m[2]:m[3]], text[m[4]:m[5]]
		before, _ := utf8.DecodeLastRuneInString(text[:m[2]])
		if strings.ContainsRune("・･=＝", before) || unicode.Is(unicode.Han, before) || !aloneInKatakana(text, word) {
			continue // a part of a longer name
		}
		if family, given, ok := splitJapaneseName(word); ok {
			names = append(names, katakanaFullName{word, family, given})
			continue
		}
		n := japaneseNames()
		// After a space, it may be the family name of a foreign full name (エミリー タナカさん).
		if honorific := !strings.HasPrefix(after, "で") && !strings.HasPrefix(after, "と"); honorific && before != ' ' && before != '　' &&
			n.family.counts[word] > 0 && n.given.counts[word] == 0 {
			names = append(names, katakanaFullName{word, word, ""})
		}
	}
	for _, m := range hiraganaNameRe.FindAllStringSubmatch(text, -1) {
		name := m[1] + m[2] // one of them is empty
		parts := strings.FieldsFunc(toKatakana(name), unicode.IsSpace)
		if len(parts) == 2 {
			if n := japaneseNames(); clearOrder(n.family.counts[parts[0]], n.given.counts[parts[1]], n.family.counts[parts[1]], n.given.counts[parts[0]]) {
				names = append(names, katakanaFullName{name, parts[0], parts[1]})
			}
		} else if family, given, ok := splitJapaneseName(parts[0]); ok {
			names = append(names, katakanaFullName{name, family, given})
		}
	}
	// The dictionary does not have every given name (サトウ ヒナタ). In one's own name, a word that is only
	// a family name is enough.
	for _, m := range myNameRe.FindAllStringSubmatch(text, -1) {
		n := japaneseNames()
		if _, ok := kataToRomaji(m[3]); ok && n.family.counts[m[1]] > 0 && n.given.counts[m[1]] == 0 {
			names = append(names, katakanaFullName{m[1] + m[2] + m[3], m[1], m[3]})
		}
	}
	return names
}

// aloneInKatakana reports whether word is never a part of a longer word in katakana in text: every
// occurrence is replaced by the placeholder (モリ in モリタ).
func aloneInKatakana(text, word string) bool {
	words := katakanaOnlyRe.FindAllString(text, -1)
	return !slices.ContainsFunc(words, func(w string) bool { return w != word && strings.Contains(w, word) })
}

var katakanaOnlyRe = regexp.MustCompile(`[ァ-ヺー]+`)

// toKatakana writes hiragana as katakana.
func toKatakana(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'ぁ' && r <= 'ゖ' {
			return r + 'ァ' - 'ぁ'
		}
		return r
	}, s)
}
