package main

import (
	"context"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"
)

// wholeTextRule keeps the model from answering with a part of the text ("My name is Shin Arita" →
// "シン・アリタ").
const wholeTextRule = "Translate the WHOLE text, from the first word to the last, as a full sentence if it is one. Never return only a part of it, such as only the name in it."

// wholeTextRetry is added to the prompt when the first translation left a part of the text out.
const wholeTextRetry = "\n\nIMPORTANT: A previous translation left a part of the text out. Translate every word of it."

// lettersOnly returns s in lower case without spaces, punctuation and symbols.
func lettersOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// leftPartOut reports whether the back-translation is only a piece of the source text, which shows
// that the translation left the rest out. A piece over three quarters of the text is not counted:
// a word such as "please" may be lost on the way back from a faithful translation.
func leftPartOut(source, backTranslation string) bool {
	s, b := lettersOnly(source), lettersOnly(backTranslation)
	return b != "" && strings.Contains(s, b) && utf8.RuneCountInString(b)*4 <= utf8.RuneCountInString(s)*3
}

// backTranslateWhole back-translates translated, a translation of text from src into tgt. When that
// shows that a part of the text was left out, it translates once more, and returns the second
// translation with its back-translation. So it makes one call, or three. Both translations get the
// Japanese names family name first where the target language has them so (familyNameFirst).
func backTranslateWhole(ctx context.Context, apiKey, model string, src, tgt LangInfo, text, translated string) (string, string, error) {
	translated = familyNameFirst(src, tgt, text, translated)
	back, err := callOpenAI(ctx, apiKey, model, backTranslatePrompt(src, tgt, translated))
	if err != nil || !leftPartOut(text, stripOuterQuotes(back)) {
		return translated, back, err
	}
	log.Printf("WARN: the translation left a part out: text runes=%d back runes=%d; translating again", logRunes(text), logRunes(back))
	translated, err = callOpenAI(ctx, apiKey, model, translatePrompt(src, tgt, text)+wholeTextRetry)
	if err != nil {
		return "", "", err
	}
	translated = familyNameFirst(src, tgt, text, translated)
	back, err = callOpenAI(ctx, apiKey, model, backTranslatePrompt(src, tgt, translated))
	return translated, back, err
}
