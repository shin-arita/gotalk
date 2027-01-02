package main

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/ikawaha/kagome-dict/ipa"
	"github.com/ikawaha/kagome/v2/tokenizer"
)

// introPatternDefs pairs a self-introduction regex with the minimum number of name words required.
// "my name is" is unambiguous so min=1; "I am"/"I'm" require min=2 to avoid false positives
// like "I am happy" or "I am japanese".
var introPatternDefs = []struct {
	re       *regexp.Regexp
	minWords int
}{
	{regexp.MustCompile(`(?i)\bmy\s+name\s+is\s+`), 1},
	{regexp.MustCompile(`(?i)\bi\s*'\s*m\s+`), 2},
	{regexp.MustCompile(`(?i)\bi\s+am\s+`), 2},
}

// introNamePatterns is a flat list of regexes for cheap hasIntroPatterns checks.
var introNamePatterns []*regexp.Regexp

func init() {
	for _, d := range introPatternDefs {
		introNamePatterns = append(introNamePatterns, d.re)
	}
}

// wellFormedPlaceholderRe matches a placeholder in the exact generated form (__GT_PROPN_NNN__).
var wellFormedPlaceholderRe = regexp.MustCompile(`^__GT_PROPN_\d{3}__$`)

// englishNameWordRe finds consecutive ASCII-letter runs (words) in a string.
var englishNameWordRe = regexp.MustCompile(`[a-zA-Z]+`)

// nameStopWords are words that cannot begin or appear within a person name after an intro phrase.
var nameStopWords = map[string]bool{
	// possessives/determiners
	"my": true, "your": true, "his": true, "our": true, "their": true, "its": true,
	"this": true, "that": true, "these": true, "those": true,
	// articles
	"a": true, "an": true, "the": true,
	// conjunctions
	"and": true, "but": true, "or": true, "so": true, "because": true,
	"then": true, "if": true, "when": true, "while": true,
	// pronouns
	"i": true, "you": true, "he": true, "she": true, "we": true, "they": true, "it": true,
	"me": true, "him": true, "her": true, "us": true, "them": true,
	// prepositions
	"from": true, "in": true, "at": true, "on": true, "to": true, "for": true,
	"of": true, "with": true, "by": true, "about": true,
	// auxiliaries
	"is": true, "are": true, "was": true, "were": true,
	"have": true, "has": true, "had": true, "do": true, "does": true, "did": true,
	"will": true, "would": true, "can": true, "could": true, "should": true,
	// common gerunds/verbs
	"going": true, "coming": true, "working": true, "living": true, "trying": true,
	"looking": true, "doing": true, "being": true, "having": true, "getting": true, "feeling": true,
	// other common non-name words
	"not": true, "just": true, "very": true, "here": true, "there": true, "also": true,
	"happy": true, "good": true, "bad": true, "fine": true, "great": true,
	"sorry": true, "sure": true, "new": true, "old": true,
	"please": true, "thank": true, "thanks": true,
}

type propNounType string

const (
	propNounPerson       propNounType = "person"
	propNounPlace        propNounType = "place"
	propNounOrganization propNounType = "organization"
	propNounUnknown      propNounType = "unknown"
)

type propNounEntry struct {
	Placeholder   string            `json:"placeholder"`
	Surface       string            `json:"surface"`
	RomanizedText *string           `json:"romanizedText"`
	Type          propNounType      `json:"type"`
	Translations  map[string]string `json:"translations,omitempty"`
	// GivenFirst is RomanizedText with the given name first. It is set only for a Japanese full name
	// whose family name and given name are both known.
	GivenFirst string `json:"givenFirst,omitempty"`
}

// kataToRomaji converts a katakana string to ASCII Hepburn romanization.
// Long vowels are collapsed (uu→u, ou→o, oo→o, etc.). Returns ("", false) on failure.
func kataToRomaji(kata string) (string, bool) {
	raw, ok := kataToFullRomaji(kata)
	return collapseLongVowels(raw), ok
}

// kataToFullRomaji is kataToRomaji with the long vowels as they are written in katakana (ユウキ → yuuki).
func kataToFullRomaji(kata string) (string, bool) {
	runes := []rune(kata)
	var sb strings.Builder
	i := 0
	for i < len(runes) {
		ch := runes[i]

		// Long vowel mark: drop
		if ch == 'ー' {
			i++
			continue
		}

		// Small tsu: double next consonant
		if ch == 'ッ' {
			if i+1 >= len(runes) {
				return "", false
			}
			// Get next character's romaji to find its first consonant
			next, ok := singleKataMap(runes[i+1])
			if !ok || len(next) == 0 {
				return "", false
			}
			sb.WriteByte(next[0])
			i++
			continue
		}

		// Try two-rune compound first
		if i+1 < len(runes) {
			if r, ok := compoundKataMap(runes[i], runes[i+1]); ok {
				sb.WriteString(r)
				i += 2
				continue
			}
		}

		// Single rune
		r, ok := singleKataMap(ch)
		if !ok {
			return "", false
		}
		sb.WriteString(r)
		i++
	}

	return sb.String(), true
}

func collapseLongVowels(s string) string {
	pairs := []string{"aa", "ii", "uu", "ee", "oo", "ou"}
	replacements := []string{"a", "i", "u", "e", "o", "o"}
	changed := true
	for changed {
		changed = false
		for j, p := range pairs {
			if strings.Contains(s, p) {
				s = strings.ReplaceAll(s, p, replacements[j])
				changed = true
			}
		}
	}
	return s
}

var compoundKata = map[string]string{
	"キャ": "kya", "キュ": "kyu", "キョ": "kyo",
	"シャ": "sha", "シュ": "shu", "ショ": "sho",
	"チャ": "cha", "チュ": "chu", "チョ": "cho",
	"ニャ": "nya", "ニュ": "nyu", "ニョ": "nyo",
	"ヒャ": "hya", "ヒュ": "hyu", "ヒョ": "hyo",
	"ミャ": "mya", "ミュ": "myu", "ミョ": "myo",
	"リャ": "rya", "リュ": "ryu", "リョ": "ryo",
	"ギャ": "gya", "ギュ": "gyu", "ギョ": "gyo",
	"ジャ": "ja", "ジュ": "ju", "ジョ": "jo",
	"ビャ": "bya", "ビュ": "byu", "ビョ": "byo",
	"ピャ": "pya", "ピュ": "pyu", "ピョ": "pyo",
	"ファ": "fa", "フィ": "fi", "フェ": "fe", "フォ": "fo",
	"ウィ": "wi", "ウェ": "we", "ウォ": "wo",
	"ヴァ": "va", "ヴィ": "vi", "ヴェ": "ve", "ヴォ": "vo",
}

func compoundKataMap(a, b rune) (string, bool) {
	r, ok := compoundKata[string([]rune{a, b})]
	return r, ok
}

var singleKata = map[rune]string{
	'ア': "a", 'イ': "i", 'ウ': "u", 'エ': "e", 'オ': "o",
	'カ': "ka", 'キ': "ki", 'ク': "ku", 'ケ': "ke", 'コ': "ko",
	'サ': "sa", 'シ': "shi", 'ス': "su", 'セ': "se", 'ソ': "so",
	'タ': "ta", 'チ': "chi", 'ツ': "tsu", 'テ': "te", 'ト': "to",
	'ナ': "na", 'ニ': "ni", 'ヌ': "nu", 'ネ': "ne", 'ノ': "no",
	'ハ': "ha", 'ヒ': "hi", 'フ': "fu", 'ヘ': "he", 'ホ': "ho",
	'マ': "ma", 'ミ': "mi", 'ム': "mu", 'メ': "me", 'モ': "mo",
	'ヤ': "ya", 'ユ': "yu", 'ヨ': "yo",
	'ラ': "ra", 'リ': "ri", 'ル': "ru", 'レ': "re", 'ロ': "ro",
	'ワ': "wa", 'ヲ': "o", 'ン': "n",
	'ガ': "ga", 'ギ': "gi", 'グ': "gu", 'ゲ': "ge", 'ゴ': "go",
	'ザ': "za", 'ジ': "ji", 'ズ': "zu", 'ゼ': "ze", 'ゾ': "zo",
	'ダ': "da", 'ヂ': "ji", 'ヅ': "zu", 'デ': "de", 'ド': "do",
	'バ': "ba", 'ビ': "bi", 'ブ': "bu", 'ベ': "be", 'ボ': "bo",
	'パ': "pa", 'ピ': "pi", 'プ': "pu", 'ペ': "pe", 'ポ': "po",
	'ヴ': "vu",
}

func singleKataMap(ch rune) (string, bool) {
	r, ok := singleKata[ch]
	return r, ok
}

// capitalize returns the string with its first rune uppercased.
func capitalize(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// tokenReading returns the reading from features[7], or ("", false) if unavailable.
func tokenReading(features []string) (string, bool) {
	if len(features) < 8 || features[7] == "*" {
		return "", false
	}
	return features[7], true
}

// romanizeReading converts a katakana reading to capitalized ASCII Hepburn.
// Returns ("", false) on failure.
func romanizeReading(reading string) (string, bool) {
	r, ok := kataToRomaji(reading)
	if !ok || r == "" {
		return "", false
	}
	return capitalize(r), true
}

var kagomeTok *tokenizer.Tokenizer

func getTokenizer() (*tokenizer.Tokenizer, error) {
	if kagomeTok != nil {
		return kagomeTok, nil
	}
	t, err := tokenizer.New(ipa.Dict(), tokenizer.OmitBosEos())
	if err != nil {
		return nil, err
	}
	kagomeTok = t
	return t, nil
}

// isPureKatakana returns true if every rune in s is a katakana character.
func isPureKatakana(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '゠' || r > 'ヿ' {
			return false
		}
	}
	return true
}

// foreignSurnames are Chinese and Korean family names of one character that are rare as Japanese ones.
// The dictionary has only the Japanese reading of most of them (王 → オウ).
const foreignSurnames = "王李張陳劉楊趙黄周徐孫朱郭鄭謝許馮鄧曹彭蔡蒋魏金朴崔尹"

// isForeignName reports whether the name is left to OpenAI instead of a placeholder, because its
// reading does not give its usual spelling: a name in katakana (アメリカ would become Amerika, and
// マイケル・ジャクソン マイケル・Jakuson), or a Chinese or Korean family name alone.
func isForeignName(surface string, ptype propNounType) bool {
	return isPureKatakana(surface) ||
		(ptype == propNounPerson && len([]rune(surface)) == 1 && strings.Contains(foreignSurnames, surface))
}

// foreignPlaces are places outside Japan whose Japanese reading is not their usual name (北京 → ペキン).
var foreignPlaces = map[string]bool{
	"香港": true, "北京": true, "上海": true, "台北": true, "南京": true, "重慶": true, "広州": true, "深圳": true, "青島": true, "大連": true, "釜山": true, "仁川": true,
}

// isForeignPlaceOrCountry reports whether the token is a country, Japan too (日本 would become Nippon and
// 中国 Chugoku), or one of foreignPlaces. Like isForeignName, it is left to OpenAI.
func isForeignPlaceOrCountry(tok tokenizer.Token) bool {
	f := tok.Features()
	return len(f) >= 4 && f[2] == "地域" && f[3] == "国" || foreignPlaces[tok.Surface]
}

// isProperNoun returns true if the token features indicate 名詞・固有名詞.
func isProperNounFeatures(features []string) bool {
	return len(features) >= 2 && features[0] == "名詞" && features[1] == "固有名詞"
}

// propNounTypeFromFeatures maps features[2] to propNounType.
func propNounTypeFromFeatures(features []string) propNounType {
	if len(features) < 3 {
		return propNounUnknown
	}
	switch features[2] {
	case "人名":
		return propNounPerson
	case "地域":
		return propNounPlace
	case "組織":
		return propNounOrganization
	default:
		return propNounUnknown
	}
}

// extractEnglishIntroNames detects person names following self-introduction patterns
// ("my name is", "I am", "I'm") in the text. Returns raw name surface strings.
// Works regardless of casing, so speech-recognition output like "shin arita" is captured.
// Stops collecting name words at sentence punctuation or stop words.
func extractEnglishIntroNames(text string) []string {
	seen := map[string]bool{}
	var names []string

	for _, def := range introPatternDefs {
		locs := def.re.FindAllStringIndex(text, -1)
		for _, loc := range locs {
			rest := text[loc[1]:]
			if len(rest) == 0 {
				continue
			}
			// Skip if rest doesn't start with a letter (e.g. digit, placeholder underscore)
			if !unicode.IsLetter([]rune(rest)[0]) {
				continue
			}
			// Collect name words, stopping at sentence punctuation between words
			wordMatches := englishNameWordRe.FindAllStringIndex(rest, -1)
			var nameParts []string
			prevEnd := 0
			for _, wm := range wordMatches {
				between := rest[prevEnd:wm[0]]
				// Stop if punctuation or placeholder boundary appears between words
				if strings.ContainsAny(between, ".!?,;:_") {
					break
				}
				w := rest[wm[0]:wm[1]]
				if nameStopWords[strings.ToLower(w)] {
					break
				}
				nameParts = append(nameParts, w)
				if len(nameParts) >= 3 {
					break
				}
				prevEnd = wm[1]
			}
			if len(nameParts) < def.minWords {
				continue
			}
			name := strings.Join(nameParts, " ")
			lower := strings.ToLower(name)
			if seen[lower] {
				continue
			}
			seen[lower] = true
			names = append(names, name)
		}
	}
	return names
}

// hasIntroPatterns reports whether text contains a self-introduction pattern.
// Used as a cheap pre-check before running full proper noun protection.
func hasIntroPatterns(text string) bool {
	for _, pat := range introNamePatterns {
		if pat.MatchString(text) {
			return true
		}
	}
	return false
}

// extractAllProperNouns merges Kagome-based Japanese proper noun extraction with
// English self-introduction name detection into a single numbered entry list.
// Kagome is only invoked when the text contains Japanese characters, avoiding
// unexpected matches on ASCII text.
func extractAllProperNouns(text string) ([]propNounEntry, error) {
	var entries []propNounEntry

	if hasJapaneseChars(text) {
		var err error
		entries, err = extractProperNouns(text)
		if err != nil {
			return nil, err
		}
	}

	known := make(map[string]bool, len(entries))
	for _, e := range entries {
		known[strings.ToLower(e.Surface)] = true
	}

	offset := len(entries)
	for _, name := range extractEnglishIntroNames(text) {
		lower := strings.ToLower(name)
		if known[lower] {
			continue
		}
		known[lower] = true
		// Without a romanized form, the name is shown as it was said, in every language.
		entries = append(entries, propNounEntry{
			Placeholder:  fmt.Sprintf("__GT_PROPN_%03d__", offset),
			Surface:      name,
			Type:         propNounPerson,
			Translations: map[string]string{"en": name},
		})
		offset++
	}

	return entries, nil
}

// extractProperNouns tokenizes text and extracts proper nouns with compound facility merging.
// Returns nil entries and a warning-logged error on tokenizer failure.
func extractProperNouns(text string) ([]propNounEntry, error) {
	t, err := getTokenizer()
	if err != nil {
		return nil, fmt.Errorf("kagome tokenizer init failed: %w", err)
	}

	tokens := t.Tokenize(text)

	type rawEntry struct {
		surface  string
		readings []string // per-token readings for compound
		ptype    propNounType
		fullName bool // a family name followed by a given name
	}

	var raws []rawEntry
	surfaceIndex := map[string]int{} // surface → index in raws

	// The names written by their sound (アリタ シン) come first: the dictionary does not have them as names.
	for _, n := range append(katakanaFullNames(text), spokenNames(text)...) {
		if _, exists := surfaceIndex[n.surface]; exists {
			continue
		}
		surfaceIndex[n.surface] = len(raws)
		raw := rawEntry{surface: n.surface, readings: []string{n.family}, ptype: propNounPerson}
		if n.given != "" {
			raw.readings, raw.fullName = append(raw.readings, n.given), true
		}
		raws = append(raws, raw)
	}

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		features := tok.Features()
		if !isProperNounFeatures(features) {
			continue
		}

		surface := tok.Surface
		ptype := propNounTypeFromFeatures(features)
		introduced := isIntroducedFullName(tokens, i)
		if introduced {
			ptype = propNounPerson
		}
		fullName := false

		// Collect readings for this base token
		var readings []string
		if r, ok := tokenReading(features); ok {
			readings = append(readings, r)
		}

		// Compound: person name (surname + given name).
		// Merges when next token is also 固有名詞・人名, OR is a short (≤3 chars) katakana
		// sequence immediately following the surname — katakana given names (e.g. シン, ケン)
		// are often absent from the IPA dictionary and would otherwise reach the AI untranslated.
		if ptype == propNounPerson && i+1 < len(tokens) {
			next := tokens[i+1]
			nextFeatures := next.Features()
			isNextPersonName := len(nextFeatures) >= 3 && nextFeatures[0] == "名詞" && nextFeatures[1] == "固有名詞" && nextFeatures[2] == "人名"
			isNextShortKatakana := isPureKatakana(next.Surface) && len([]rune(next.Surface)) <= 3
			if isNextPersonName || isNextShortKatakana || introduced {
				fullName = introduced || (isNameKind(features, "姓") && (isNameKind(nextFeatures, "名") || !isNextPersonName) && !givenNameMayContinue(tokens, i+2))
				surface += next.Surface
				if r, ok := tokenReading(nextFeatures); ok {
					readings = append(readings, r)
				} else if isNextShortKatakana {
					readings = append(readings, next.Surface)
				}
				i++ // consume given name token
			}
		}

		if isForeignName(surface, ptype) || (ptype == propNounPlace && isForeignPlaceOrCountry(tok)) {
			continue
		}

		if idx, exists := surfaceIndex[surface]; exists {
			_ = idx // already recorded; same placeholder will be reused
			continue
		}
		surfaceIndex[surface] = len(raws)
		raws = append(raws, rawEntry{surface: surface, readings: readings, ptype: ptype, fullName: fullName})
	}

	// Build entries with placeholders
	entries := make([]propNounEntry, len(raws))
	for i, raw := range raws {
		placeholder := fmt.Sprintf("__GT_PROPN_%03d__", i)
		var romanizedText *string
		givenFirst := ""
		if len(raw.readings) > 0 {
			// Romanize each reading separately, capitalize each, join with space
			var parts []string
			allOK := true
			for _, r := range raw.readings {
				rom, ok := romanizeReading(r)
				if !ok {
					allOK = false
					break
				}
				parts = append(parts, rom)
			}
			if allOK && len(parts) > 0 {
				joined := strings.Join(parts, " ")
				romanizedText = &joined
				if raw.fullName && len(parts) == 2 {
					givenFirst = parts[1] + " " + parts[0]
				}
			}
		}
		translations := map[string]string{"ja": raw.surface}
		entries[i] = propNounEntry{
			Placeholder:   placeholder,
			Surface:       raw.surface,
			RomanizedText: romanizedText,
			GivenFirst:    givenFirst,
			Type:          raw.ptype,
			Translations:  translations,
		}
	}
	return entries, nil
}

// replacePlaceholders replaces proper noun surfaces in text with their placeholders.
// Longer surfaces are replaced first (longest match).
func replacePlaceholders(text string, entries []propNounEntry) string {
	sorted := make([]propNounEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].Surface) > len(sorted[j].Surface)
	})
	for _, e := range sorted {
		text = strings.ReplaceAll(text, e.Surface, e.Placeholder)
	}
	return text
}

// expectedCounts returns a map of placeholder → expected occurrence count in placeholderText.
func expectedCounts(placeholderText string, entries []propNounEntry) map[string]int {
	counts := make(map[string]int, len(entries))
	for _, e := range entries {
		counts[e.Placeholder] = strings.Count(placeholderText, e.Placeholder)
	}
	return counts
}

// validatePlaceholders verifies that each placeholder in expected appears the correct number of times
// in output, and that no unknown placeholders exist.
// Every occurrence of the "__GT_PROPN_" prefix must form a known placeholder that does not
// overlap the previous one; an unknown placeholder, a malformed one (e.g. missing the closing "__"),
// or placeholders sharing underscores (e.g. "__GT_PROPN_000___GT_PROPN_001__") fail validation.
func validatePlaceholders(output string, entries []propNounEntry, expected map[string]int) error {
	knownSet := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		knownSet[e.Placeholder] = struct{}{}
	}

	// Check all expected placeholders appear the right number of times
	for ph, count := range expected {
		got := strings.Count(output, ph)
		if got != count {
			return fmt.Errorf("placeholder %s: expected %d occurrences, got %d", ph, count, got)
		}
	}

	// Check no unexpected placeholders appear
	// Scan for __GT_PROPN_NNN__ patterns
	// Search for the next prefix from the character after the previous one, so that a prefix
	// starting inside the previous placeholder's closing "__" is still found.
	const prefix = "__GT_PROPN_"
	pos, prevEnd := 0, 0
	for {
		idx := strings.Index(output[pos:], prefix)
		if idx < 0 {
			break
		}
		start := pos + idx
		if start < prevEnd {
			return fmt.Errorf("overlapping placeholder at byte %d in output", start)
		}
		rest := output[start+len(prefix):]
		end := strings.Index(rest, "__")
		if end < 0 {
			return fmt.Errorf("malformed placeholder at byte %d in output", start)
		}
		ph := prefix + rest[:end] + "__"
		if _, ok := knownSet[ph]; !ok {
			// Include the token only when it is a well-formed placeholder generated by the model
			// (no user text); otherwise report the byte offset only.
			if wellFormedPlaceholderRe.MatchString(ph) {
				return fmt.Errorf("unknown placeholder %s at byte %d in output", ph, start)
			}
			return fmt.Errorf("unknown placeholder at byte %d in output", start)
		}
		prevEnd = start + len(ph)
		pos = start + 1
	}
	return nil
}

// romanizedFor returns the romanized form in the name order of langID, or the surface without one.
func (e propNounEntry) romanizedFor(langID string) string {
	switch {
	case e.GivenFirst != "" && givenNameFirst[langID]:
		return e.GivenFirst
	case e.RomanizedText != nil:
		return *e.RomanizedText
	default:
		return e.Surface
	}
}

// restoreForLang replaces placeholders with the most appropriate form for langID.
// Priority: Translations[langID] → romanized form in the name order of langID → Surface.
func restoreForLang(text string, entries []propNounEntry, langID string) string {
	for _, e := range entries {
		form, ok := e.Translations[langID]
		if !ok {
			form = e.romanizedFor(langID)
		}
		text = strings.ReplaceAll(text, e.Placeholder, form)
	}
	return text
}

// restoreWithRomanized replaces placeholders in text with the romanized form in the name order of
// langID (or the surface without one).
func restoreWithRomanized(text string, entries []propNounEntry, langID string) string {
	for _, e := range entries {
		text = strings.ReplaceAll(text, e.Placeholder, e.romanizedFor(langID))
	}
	return text
}

// hasJapaneseChars returns true if s contains at least one hiragana, katakana, or CJK character.
func hasJapaneseChars(s string) bool {
	for _, r := range s {
		if (r >= '぀' && r <= 'ゟ') || // Hiragana
			(r >= '゠' && r <= 'ヿ') || // Katakana
			(r >= '一' && r <= '鿿') || // CJK unified
			(r >= '㐀' && r <= '䶿') { // CJK extension A
			return true
		}
	}
	return false
}

// hasKana returns true if s contains at least one hiragana or katakana character (full or half width).
// The middle dot (・) is not counted: Chinese text also uses it between the parts of foreign names.
func hasKana(s string) bool {
	for _, r := range s {
		if (r >= 'ぁ' && r <= 'ゟ') || // Hiragana
			(r >= 'ァ' && r <= 'ヿ' && r != '・') || // Katakana
			(r >= 'ｦ' && r <= 'ﾟ') { // Half-width katakana
			return true
		}
	}
	return false
}

// collectMissingPlaceholders returns placeholders that appear fewer times than expected in output.
func collectMissingPlaceholders(output string, expected map[string]int) []string {
	var missing []string
	for ph, count := range expected {
		if strings.Count(output, ph) < count {
			missing = append(missing, ph)
		}
	}
	sort.Strings(missing)
	return missing
}

// buildRetryPrompt appends a critical reminder about placeholders to basePrompt.
// When no placeholder was dropped (e.g. duplicated, unknown, or malformed placeholders),
// it asks for the input placeholders to be kept exactly instead of listing omitted ones.
func buildRetryPrompt(basePrompt string, missingPlaceholders []string) string {
	var sb strings.Builder
	sb.WriteString(basePrompt)
	if len(missingPlaceholders) == 0 {
		sb.WriteString("\n\n[CRITICAL RETRY] Your previous response did not keep the placeholders exactly. Include each placeholder from the input verbatim and exactly as many times as it appears in the input — do NOT translate, modify, split, duplicate, or invent placeholders.\n")
		return sb.String()
	}
	sb.WriteString("\n\n[CRITICAL RETRY] Your previous response omitted the following placeholder(s). You MUST include each one verbatim — do NOT translate, modify, split, or omit:\n")
	for _, ph := range missingPlaceholders {
		sb.WriteString("  " + ph + "\n")
	}
	sb.WriteString("Do NOT invent placeholders that are not in the input, and include each placeholder from the input verbatim exactly as many times as it appears in the input.\n")
	return sb.String()
}

// onlyPlaceholders reports whether text has no words besides the placeholders.
func onlyPlaceholders(text string, entries []propNounEntry) bool {
	for _, e := range entries {
		text = strings.ReplaceAll(text, e.Placeholder, "")
	}
	return lettersOnly(text) == ""
}

// runProtectedTranslation runs the full protection pipeline:
// 1. Extract proper nouns with extract
// 2. Replace with placeholders (and validate the replaced text itself)
// 3. Call translate
// 4. Validate (retry once on failure, or when only the names came back; maxTranslationRetries)
// 5. Call back-translate
// 6. Validate (retry once on failure; maxTranslationRetries)
// 7. When neither was retried and the back-translation shows that a part was left out, do 3 and 5 again
// So it makes at most maxTranslationCalls OpenAI calls, all with ctx.
// Returns translatedRaw (with placeholders), backTranslationRaw (with placeholders), entries, error.
// On success: returns (translatedRaw, backTranslationRaw, entries, nil).
// If text already contains "__GT_PROPN_", no proper noun is extracted, or the replaced text fails
// placeholder validation: returns ("", "", nil, nil) — caller uses unprotected translation.
// On tokenizer failure: returns ("", "", nil, err) — caller should fall back to unprotected translation.
// On OpenAI call failure (including the retry call): returns ("", "", entries, err).
// On placeholder validation failure after the retry: returns ("", "", entries, err) whose message
// contains the "proper_noun_protection_failed" sentinel.
func runProtectedTranslation(
	ctx context.Context,
	apiKey, model string,
	text string,
	extract func(string) ([]propNounEntry, error),
	translatePromptFn func(placeholderText string) string,
	backTranslatePromptFn func(translatedRaw string) string,
) (translatedRaw, backTranslationRaw string, entries []propNounEntry, err error) {

	// Input that already contains the placeholder prefix would collide with generated placeholders
	// in validation and restoration, so skip protection and let the caller use normal translation.
	if strings.Contains(text, "__GT_PROPN_") {
		log.Printf("WARN: input contains placeholder prefix %q; skipping proper noun protection", "__GT_PROPN_")
		return "", "", nil, nil
	}

	entries, err = extract(text)
	if err != nil {
		log.Printf("WARN: proper noun extraction failed: %v", err)
		return "", "", nil, err
	}

	if len(entries) == 0 {
		return "", "", nil, nil // caller uses normal translation
	}

	placeholderText := replacePlaceholders(text, entries)
	expected := expectedCounts(placeholderText, entries)

	// The replaced text itself must pass validation; otherwise surrounding characters joined with a
	// placeholder (e.g. "__GT_PROPN_000__GT_PROPN_1__") and even a faithful response would fail.
	if valErr := validatePlaceholders(placeholderText, entries, expected); valErr != nil {
		log.Printf("WARN: placeholder text does not pass validation (%v); skipping proper noun protection", valErr)
		return "", "", nil, nil
	}

	debugLog("固有名詞保護前テキスト: %q", text)
	debugLog("固有名詞保護後テキスト: %q", placeholderText)
	for _, e := range entries {
		rom := "(なし)"
		if e.RomanizedText != nil {
			rom = *e.RomanizedText
		}
		debugLog("保護マップ: %s → %q [romanized: %s] [givenFirst: %q]", e.Placeholder, e.Surface, rom, e.GivenFirst)
	}

	// Step 1: translate
	txPrompt := translatePromptFn(placeholderText)
	debugLog("翻訳プロンプト:\n%s", txPrompt)
	debugLog("OpenAI 翻訳対象テキスト: %q", placeholderText)
	translatedRaw, err = callOpenAI(ctx, apiKey, model, txPrompt)
	if err != nil {
		return "", "", entries, fmt.Errorf("translation failed: %w", err)
	}
	debugLog("OpenAI 翻訳 生レスポンス: %q", translatedRaw)
	retryPrompt := ""
	if valErr := validatePlaceholders(translatedRaw, entries, expected); valErr != nil {
		missing := collectMissingPlaceholders(translatedRaw, expected)
		debugLog("プレースホルダ欠落 (翻訳): %v — 再翻訳します", missing)
		retryPrompt = buildRetryPrompt(txPrompt, missing)
	} else if onlyPlaceholders(translatedRaw, entries) && !onlyPlaceholders(placeholderText, entries) {
		log.Printf("WARN: the translation has only the names: text runes=%d; translating again", logRunes(text))
		retryPrompt = txPrompt + wholeTextRetry
	}
	if retryPrompt != "" {
		translatedRaw, err = callOpenAI(ctx, apiKey, model, retryPrompt)
		if err != nil {
			return "", "", entries, fmt.Errorf("translation retry failed: %w", err)
		}
		debugLog("OpenAI 再翻訳 生レスポンス: %q", translatedRaw)
		if err = validatePlaceholders(translatedRaw, entries, expected); err != nil {
			debugLog("プレースホルダ欠落 再試行後も失敗 (翻訳): %v", err)
			return "", "", entries, fmt.Errorf("proper_noun_protection_failed: translation: %w", err)
		}
	}

	// Step 2: back-translate
	debugLog("バックトランスレーション入力: %q", translatedRaw)
	btPrompt := backTranslatePromptFn(translatedRaw)
	debugLog("バックトランスレーション プロンプト:\n%s", btPrompt)
	backTranslationRaw, err = callOpenAI(ctx, apiKey, model, btPrompt)
	backRetried := false
	if err != nil {
		return "", "", entries, fmt.Errorf("back-translation failed: %w", err)
	}
	debugLog("バックトランスレーション 生レスポンス: %q", backTranslationRaw)
	if valErr := validatePlaceholders(backTranslationRaw, entries, expected); valErr != nil {
		missing := collectMissingPlaceholders(backTranslationRaw, expected)
		debugLog("プレースホルダ欠落 (バックトランスレーション): %v — 再翻訳します", missing)
		retryBtPrompt := buildRetryPrompt(btPrompt, missing)
		backRetried = true
		backTranslationRaw, err = callOpenAI(ctx, apiKey, model, retryBtPrompt)
		if err != nil {
			return "", "", entries, fmt.Errorf("back-translation retry failed: %w", err)
		}
		debugLog("OpenAI 再バックトランスレーション 生レスポンス: %q", backTranslationRaw)
		if err = validatePlaceholders(backTranslationRaw, entries, expected); err != nil {
			debugLog("プレースホルダ欠落 再試行後も失敗 (バックトランスレーション): %v", err)
			return "", "", entries, fmt.Errorf("proper_noun_protection_failed: back-translation: %w", err)
		}
	}

	// Step 3: when a part of the text was left out, do both again with the calls that are left. An answer
	// with broken placeholders is not used.
	if retryPrompt == "" && !backRetried && leftPartOut(placeholderText, backTranslationRaw) {
		log.Printf("WARN: the translation left a part out: text runes=%d back runes=%d; translating again", logRunes(text), logRunes(backTranslationRaw))
		whole, err := callOpenAI(ctx, apiKey, model, txPrompt+wholeTextRetry)
		if err != nil {
			return "", "", entries, fmt.Errorf("translation failed: %w", err)
		}
		if validatePlaceholders(whole, entries, expected) == nil {
			back, err := callOpenAI(ctx, apiKey, model, backTranslatePromptFn(whole))
			if err != nil {
				return "", "", entries, fmt.Errorf("back-translation failed: %w", err)
			}
			if validatePlaceholders(back, entries, expected) == nil {
				return whole, back, entries, nil
			}
		}
	}

	return translatedRaw, backTranslationRaw, entries, nil
}
