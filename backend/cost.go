package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"unicode/utf8"
)

// The most one OpenAI call can cost, and what it did cost (docs/rate-limit-design.md 10).
// Costs are in nanodollars, so that every price is a whole number per token. The official prices
// were checked on 2026-12-31; the calculation holds only for the models in pricedModels.

const (
	nanoPerUnit = 1_000_000 // one quota unit is $0.001

	// gpt-6-luna, per token. Input is counted at the price of a cache write, the highest one.
	responsesInputNano  = 125 // $0.125 per 1M tokens
	responsesOutputNano = 500 // $0.50 per 1M tokens

	// gpt-transcribe: $0.0045 per minute of audio.
	transcriptionSecondNano = 75_000
	// transcriptionUnits is the reservation for one recording of at most 60 seconds ($0.0045).
	transcriptionUnits = 6

	// gpt-realtime-2.1-mini, per token.
	ttsTextInputNano   = 600    // $0.60 per 1M tokens
	ttsTextOutputNano  = 2_400  // $2.40 per 1M tokens
	ttsAudioOutputNano = 20_000 // $20 per 1M tokens (1 token per 50 ms)

	// photoImageTokens is reserved for the image. detail "high" is at most 2,500 patches, and the
	// published factors are 1.2 tokens per patch, so this leaves room for a model with a larger one.
	photoImageTokens = 10_000

	// TTS may use this many output tokens: 10 seconds, and half a second for each character.
	ttsBaseOutputTokens    = 200
	ttsOutputTokensPerRune = 10
)

// pricedModels lists, for each setting, the only model whose prices are used above.
var pricedModels = [][2]string{
	{"OPENAI_MODEL", "gpt-6-luna"},
	{"OPENAI_VISION_MODEL", defaultVisionModel},
	{"OPENAI_TRANSCRIBE_MODEL", defaultTranscribeModel},
	{"OPENAI_TTS_MODEL", defaultTTSModel},
}

// checkPricedModels stops the server from starting with a model whose price is not known here,
// because its calls could cost more than they reserve.
func checkPricedModels() error {
	for _, m := range pricedModels {
		if v := os.Getenv(m[0]); v != "" && v != m[1] {
			return fmt.Errorf("%s must be %s: the prices of other models are not in cost.go", m[0], m[1])
		}
	}
	return nil
}

// unitsFor rounds a cost up to quota units. Used for the most a call can cost and for a sum, not for
// what each call did cost: most calls cost far less than one unit.
func unitsFor(nano int64) int { return int((nano + nanoPerUnit - 1) / nanoPerUnit) }

// responsesMaxUnits is the most a Responses API call can cost. A token is at least one byte, so
// inputBytes (the request without the image) is never less than its number of text tokens.
func responsesMaxUnits(inputBytes, imageTokens, maxOutput int) int {
	return unitsFor(int64(inputBytes+imageTokens)*responsesInputNano + int64(maxOutput)*responsesOutputNano)
}

// ttsMaxOutputTokens is the output limit sent with a text. A fixed limit would let a short text
// cost as much as a long one, so the reservation could not be small.
func ttsMaxOutputTokens(text string) int {
	return min(maxTTSOutputTokens, ttsBaseOutputTokens+ttsOutputTokensPerRune*utf8.RuneCountInString(text))
}

func ttsMaxUnits(inputBytes, maxOutput int) int {
	return unitsFor(int64(inputBytes)*ttsTextInputNano + int64(maxOutput)*ttsAudioOutputNano)
}

// errNoUsage is returned when a response does not tell its usage in the expected form. The
// reservation is then kept.
var errNoUsage = errors.New("no usable usage")

func responsesCost(usage json.RawMessage) (int64, error) {
	var u struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
	}
	if json.Unmarshal(usage, &u) != nil || u.Input == nil || u.Output == nil || *u.Input < 0 || *u.Output < 0 {
		return 0, errNoUsage
	}
	return *u.Input*responsesInputNano + *u.Output*responsesOutputNano, nil
}

// transcriptionCost uses only a duration, which is what the price is for. Tokens have no price.
func transcriptionCost(usage json.RawMessage) (int64, error) {
	var u struct {
		Type    string   `json:"type"`
		Seconds *float64 `json:"seconds"`
	}
	if json.Unmarshal(usage, &u) != nil || u.Type != "duration" || u.Seconds == nil || *u.Seconds < 0 {
		return 0, errNoUsage
	}
	return int64(*u.Seconds * transcriptionSecondNano), nil
}

func ttsCost(usage json.RawMessage) (int64, error) {
	var u struct {
		Input   *int64 `json:"input_tokens"`
		Output  *int64 `json:"output_tokens"`
		Details struct {
			Text int64 `json:"text_tokens"`
		} `json:"output_token_details"`
	}
	if json.Unmarshal(usage, &u) != nil || u.Input == nil || u.Output == nil ||
		*u.Input < 0 || u.Details.Text < 0 || u.Details.Text > *u.Output {
		return 0, errNoUsage
	}
	return *u.Input*ttsTextInputNano + u.Details.Text*ttsTextOutputNano + (*u.Output-u.Details.Text)*ttsAudioOutputNano, nil
}
