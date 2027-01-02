package main

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/ikawaha/kagome-dict/ipa"
)

// Japanese full names written by their sound: アリタ シン in a Japanese text, and Taro Tanaka in an
// English one (docs/proper-noun-protection.md 11). The dictionary tells the family name from the given
// name by the readings it has for names in Chinese characters. A name that could be read either way, or
// that is not in the dictionary, is left to OpenAI.

// readings has the katakana readings of a kind of Japanese names, and how many names have each.
type readings struct {
	counts map[string]int
	// romaji is the same by lower case romaji, without long vowels as kataToRomaji writes it.
	romaji map[string]romajiReading
	// full has the readings by romaji with the long vowels (yuuki → ユウキ).
	full map[string]string
}

// romajiReading is the usual katakana for a romaji, and how many names have that romaji. long is the
// usual one of its readings with a long vowel, if it has any, for a name spelled so (Ohtani).
type romajiReading struct {
	kata, long string
	count      int
}

type nameReadings struct{ family, given readings }

var japaneseNames = sync.OnceValue(func() nameReadings {
	family, given := map[string]int{}, map[string]int{} // reading → how many names have it
	d := ipa.Dict()
	for i, pos := range d.POSTable.POSs {
		if i >= len(d.Contents) || len(pos) < 4 || d.POSTable.NameList[pos[2]] != "人名" {
			continue
		}
		content := d.Contents[i]
		if len(content) < 4 || !hasHan(content[2]) {
			continue
		}
		base, reading := content[2], content[3] // the same as Features()[6] and [7]
		switch d.POSTable.NameList[pos[3]] {
		case "姓":
			if !maybeForeignFamilyName(base, reading) {
				family[reading]++
			}
		case "名":
			given[reading]++
		}
	}
	return nameReadings{newReadings(family), newReadings(given)}
})

// clearOrder reports whether the order of two words, a family name and a given name, is clear: many
// more names have them so than the other way around. The counts are how many family and given names have
// the first word as their reading, and then the second word, for each order.
func clearOrder(family, given, reverseFamily, reverseGiven int) bool {
	return family*given > 4*reverseFamily*reverseGiven
}

func newReadings(counts map[string]int) readings {
	full := map[string]string{}
	for _, reading := range slices.Sorted(maps.Keys(counts)) {
		if romaji, ok := kataToFullRomaji(reading); ok && counts[reading] > counts[full[romaji]] {
			full[romaji] = reading
		}
	}
	return readings{counts, usualReadings(counts), full}
}

// usualReadings returns the readings by romaji. Romaji does not tell a long vowel (Taro is タロウ, and
// Yuki ユキ or ユウキ), so the reading of the most names is taken, or the one as it is spelled when
// nearly as many names have it.
func usualReadings(counts map[string]int) map[string]romajiReading {
	usual, shortest := map[string]romajiReading{}, map[string]string{}
	for reading := range counts {
		if romaji, ok := kataToRomaji(reading); ok && (shortest[romaji] == "" || len(reading) < len(shortest[romaji])) {
			shortest[romaji] = reading
		}
	}
	for _, reading := range slices.Sorted(maps.Keys(counts)) {
		romaji, ok := kataToRomaji(reading)
		if !ok || romaji == "" {
			continue
		}
		u, exists := usual[romaji]
		if !exists || betterReading(reading, counts[reading], u.kata, counts[u.kata]) {
			u.kata = reading
		}
		u.count += counts[reading]
		if spelled := len([]rune(reading)) == len([]rune(shortest[romaji])); !spelled && counts[reading] > counts[u.long] {
			u.long = reading
		}
		usual[romaji] = u
	}
	return usual
}

func betterReading(a string, countA int, b string, countB int) bool {
	lenA, lenB := len([]rune(a)), len([]rune(b))
	switch {
	case lenA < lenB:
		return countA*3 > countB*2
	case lenA > lenB:
		return countB*3 <= countA*2
	case countA != countB:
		return countA > countB
	default:
		return a < b
	}
}

func hasHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// maybeForeignFamilyName reports whether the family name may be a Chinese or Korean one when it is
// written by its sound (金 キム, 林 リン, 安 アン).
func maybeForeignFamilyName(base, reading string) bool {
	r := []rune(reading)
	return isForeignName(base, propNounPerson) || len(r) < 2 || (len(r) == 2 && r[1] == 'ン')
}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

var (
	// unsureGivenNames are readings of given names that do not show a Japanese person: English words, names
	// as usual in the West (Karen Tanaka), and words that begin the name of a place (Minami Ota).
	unsureGivenNames = wordSet("a ai an bi bin china den do gen gin go hi hide ho iso kenya kin mane mayo mine ni ran ri rio rise sake so soho son suzuki take tan to token toyota unto " +
		"ana anna dan ema erika joan jon kai karen ken mari maria marie marina mario maya mimi moe naomi noa nora sara sue " +
		"higashi kami kita minami moto naka nishi shimo")
	// unsureFamilyNames are English words that are readings of family names too, and the ends of other
	// proper nouns (Hikari Osaka, Aoi Matsuri, Mai Tai).
	unsureFamilyNames = wordSet("ago aka arise era go i matsuri mega mine mo nara ni no nose note o one osaka sake semi so soda sue take tai to tone wake yama yoga")
	// shinPlaces are the places that stations such as Shin Osaka are named after.
	shinPlaces = wordSet("akitsu aomori fuji hakodate hanamaki imamiya iwakuni kawasaki kiba kobe koiwa kurashiki matsudo minamata nagoya nakano okubo onomichi osaka sapporo shimonoseki shirakawa takaoka tamana tosu toyama urayasu yamaguchi yatsushiro yokohama")
)

var katakanaWordsRe = regexp.MustCompile(`[ァ-ヺー]+(?:[ 　・･=＝][ァ-ヺー]+)*`)

// katakanaFullName is a Japanese full name in katakana: surface is family, a space and given.
type katakanaFullName struct{ surface, family, given string }

// katakanaFullNames returns the names in text like アリタ シン: two words with a space or ・ between them,
// of which the first is clearly the family name.
func katakanaFullNames(text string) []katakanaFullName {
	var names []katakanaFullName
	for _, s := range katakanaWordsRe.FindAllString(text, -1) {
		parts := strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" 　・･", r) })
		if len(parts) != 2 {
			continue
		}
		n := japaneseNames()
		family, given := parts[0], parts[1]
		if clearOrder(n.family.counts[family], n.given.counts[given], n.family.counts[given], n.given.counts[family]) {
			names = append(names, katakanaFullName{s, family, given})
		}
	}
	return names
}

// latinFullName is a Japanese full name in Latin letters, given name first. surface is as it stands in
// the text, and the katakana ones are the usual readings.
type latinFullName struct{ surface, given, family, givenKata, familyKata string }

// latinFullNames returns the names in text like Taro Tanaka: two words side by side, of which the
// first is clearly the given name. They begin with capital letters, or follow "my name is".
func latinFullNames(text string) []latinFullName {
	var names []latinFullName
	introduced := extractEnglishIntroNames(text)
	words := englishNameWordRe.FindAllStringIndex(text, -1)
	for i := 0; i+1 < len(words); i++ {
		a, b := words[i], words[i+1]
		if strings.Trim(text[a[1]:b[0]], " ") != "" || !wordAlone(text, a[0], a[1]) || !wordAlone(text, b[0], b[1]) {
			continue
		}
		given, family := text[a[0]:a[1]], text[b[0]:b[1]]
		g, f := plainRomaji(given), plainRomaji(family)
		if !(unicode.IsUpper(rune(given[0])) && unicode.IsUpper(rune(family[0]))) && !slices.Contains(introduced, given+" "+family) {
			continue
		}
		if unsureGivenNames[g] || unsureFamilyNames[f] || nameStopWords[g] || (g == "shin" && shinPlaces[f]) {
			continue
		}
		n := japaneseNames()
		givenReading, familyReading := n.given.romaji[g], n.family.romaji[f]
		if !clearOrder(familyReading.count, givenReading.count, n.family.romaji[g].count, n.given.romaji[f].count) {
			continue
		}
		names = append(names, latinFullName{text[a[0]:b[1]], given, family, n.given.forWord(given), n.family.forWord(family)})
		i++
	}
	return names
}

// longO is the h that marks a long o (Ohtani, Satoh).
var longO = regexp.MustCompile(`oh([^aiueoy]|$)`)

// forWord returns the katakana for a name as it is spelled: with the long vowels that the spelling shows
// (Yuuki, Ohtani), or else the usual one.
func (r readings) forWord(word string) string {
	word = strings.ToLower(word)
	usual := r.romaji[plainRomaji(word)]
	switch {
	case collapseLongVowels(word) != word && r.full[word] != "":
		return r.full[word]
	case usual.long != "" && longO.MatchString(word):
		return usual.long
	default:
		return usual.kata
	}
}

// plainRomaji returns the word in lower case, without long vowels, as kataToRomaji writes it.
func plainRomaji(word string) string {
	return collapseLongVowels(longO.ReplaceAllString(strings.ToLower(word), "o$1"))
}

// wordAlone reports whether text[start:end], ASCII letters, is not a part of a longer word (Tên, don't,
// Min-jun).
func wordAlone(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])
	joins := func(r rune) bool {
		return r == '-' || r == '_' || unicode.Is(unicode.Latin, r) || unicode.IsMark(r) || unicode.IsNumber(r)
	}
	return before != '\'' && before != '’' && !joins(before) && !joins(after)
}

// extractLatinFullNames returns the names of latinFullNames as placeholders for translating into tgtID,
// a language that puts the family name first: タナカ タロウ in Japanese, and Tanaka Taro in the others.
// OpenAI is asked for that (nameOrderFamilyFirst, nameInJapanese), but sometimes keeps the order, or
// guesses Chinese characters.
func extractLatinFullNames(text, srcID, tgtID string) []propNounEntry {
	var entries []propNounEntry
	names := latinFullNames(text)
	times := map[string]int{}
	for _, n := range names {
		times[n.surface]++
	}
	for _, n := range names {
		// Every occurrence is replaced, so the text must not have it in a longer name too (Taro
		// Tanaka-Smith).
		if times[n.surface] != strings.Count(text, n.surface) {
			continue
		}
		times[n.surface] = -1 // once is enough
		form := capitalize(n.family) + " " + capitalize(n.given)
		if tgtID == "ja" {
			form = n.familyKata + " " + n.givenKata
		}
		entries = append(entries, propNounEntry{
			Placeholder:   fmt.Sprintf("__GT_PROPN_%03d__", len(entries)),
			Surface:       n.surface,
			RomanizedText: &form,
			Type:          propNounPerson,
			Translations:  map[string]string{srcID: n.surface},
		})
	}
	return entries
}

// englishWordsRe finds words that are English and not French, Spanish, German and so on.
var englishWordsRe = regexp.MustCompile(`(?i)\b(the|my|have|has|please|with|you|your|this|that|these|are|and|from|where|who|would|could|should|know|call|waiting|looking|i\s*['’]\s*m|i (am|was|met|need|want|will|see|think|work|live|like))\b`)

// isPlainlyEnglish reports whether the text is English without asking OpenAI: all letters are Latin ones,
// and one of the words is an English one.
func isPlainlyEnglish(text string) bool {
	otherLetter := func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }
	return !strings.ContainsFunc(text, otherLetter) && englishWordsRe.MatchString(text)
}

// familyNameFirst puts the family name first in translated, for each Japanese full name that the
// source text has given name first. It is for the text that is translated without placeholders, because
// its language is not known before (such as English or Vietnamese).
func familyNameFirst(src, tgt LangInfo, source, translated string) string {
	if !givenNameFirst[src.ID] || givenNameFirst[tgt.ID] {
		return translated
	}
	for _, n := range latinFullNames(source) {
		translated = swapName(translated, n.given, n.family)
	}
	return translated
}

// swapName writes the name given family as family given in text, in
// katakana and in Latin letters. A name of three parts is left as it is.
func swapName(text, given, family string) string {
	text = katakanaWordsRe.ReplaceAllStringFunc(text, func(s string) string {
		parts := strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" 　・･=＝", r) })
		if len(parts) != 2 || !soundsLike(parts[0], given) || !soundsLike(parts[1], family) {
			return s
		}
		return parts[1] + " " + parts[0]
	})
	// the words are ASCII letters only
	latin := regexp.MustCompile(`(?i)\b(` + given + `)( +)(` + family + `)\b`)
	return latin.ReplaceAllString(text, "$3$2$1")
}

// soundsLike reports whether the katakana word has the romaji.
func soundsLike(kata, romaji string) bool {
	r, ok := kataToRomaji(kata)
	return ok && r == plainRomaji(romaji)
}
