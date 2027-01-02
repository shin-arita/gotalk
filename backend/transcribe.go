package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strings"
)

// Transcription for /api/interpret without a transcript. One call returns both the text and the
// languages detected in the audio.

const (
	defaultTranscribeModel = "gpt-transcribe"
	transcriptionsURL      = "https://api.openai.com/v1/audio/transcriptions"
)

// transcribePrompts holds language-specific hints to improve proper-noun recognition. Japanese names are
// asked for in katakana: in Chinese characters they are a guess, and the reading that was said is lost
// (ありたしん → 有田真 → Makoto Arita).
var transcribePrompts = map[string]string{
	"ja": "日本語の会話です。固有名詞（地名・駅名・施設名・店名・会社名・ブランド名）は、ふつうの書き方で正確に書いてください。日本人の名前は、漢字を当てずに、聞こえたとおりのカタカナで、姓と名の間を空けて書いてください（例：ヤマダ ハナコです。スズキさん）。",
	"en": "English conversation. Transcribe proper nouns—people, places, stations, shops, companies, brands—accurately.",
	"zh": "这是中文对话。请准确识别专有名词，包括人名、地名、站名、设施名、店铺名、公司名和品牌名。",
	"ko": "한국어 대화입니다. 인명, 지명, 역명, 시설명, 상호명, 회사명, 브랜드명 등 고유명사를 정확하게 인식해주세요.",
	"th": "การสนทนาภาษาไทย โปรดถอดเสียงคำนามเฉพาะ เช่น ชื่อบุคคล สถานที่ สถานี ร้านค้า บริษัท และแบรนด์ให้ถูกต้อง",
	"vi": "Cuộc hội thoại tiếng Việt. Hãy nhận dạng chính xác các danh từ riêng như tên người, địa danh, tên ga, cửa hàng, công ty và thương hiệu.",
}

// baseLangCode returns the part of a language code before the region ("zh-CN" → "zh").
func baseLangCode(code string) string {
	return strings.ToLower(strings.SplitN(code, "-", 2)[0])
}

// transcribePrompt joins the hints of the two languages, because the spoken one is not known yet.
func transcribePrompt(a, b LangInfo) string {
	prompt := transcribePrompts[baseLangCode(a.ID)]
	if pb := transcribePrompts[baseLangCode(b.ID)]; pb != "" && pb != prompt {
		prompt = strings.TrimSpace(prompt + "\n" + pb)
	}
	return prompt
}

// callTranscribe transcribes audio with the OpenAI transcription API and returns the text and the
// language codes detected in the audio (lowercase; empty when none could be detected).
// languages are the languages that may be spoken, as hints.
func callTranscribe(ctx context.Context, apiKey, model string, audioData []byte, filename string, languages []string, prompt string) (text string, detected []string, err error) {
	call, err := beginOpenAICall(ctx, transcriptionUnits)
	if err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", nil, err
	}
	if _, err = part.Write(audioData); err != nil {
		return "", nil, err
	}
	fields := [][2]string{{"model", model}, {"response_format", "json"}}
	// The API takes ISO 639-1 codes, so the region is dropped and both Chinese scripts become one hint.
	sent := map[string]bool{}
	for _, l := range languages {
		if code := strings.ToLower(baseLangCode(l)); !sent[code] {
			sent[code] = true
			fields = append(fields, [2]string{"languages[]", code})
		}
	}
	if prompt != "" {
		fields = append(fields, [2]string{"prompt", prompt})
	}
	for _, f := range fields {
		if err = mw.WriteField(f[0], f[1]); err != nil {
			return "", nil, err
		}
	}
	if err = mw.Close(); err != nil {
		return "", nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, transcriptionsURL, &buf)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := openAIClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Only the error type and code are included, so that the response body never reaches the logs.
		return "", nil, newOpenAIStatusError("Transcription API status", resp)
	}

	var result struct {
		Text      string `json:"text"`
		Languages []struct {
			Code string `json:"code"`
		} `json:"languages"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", nil, fmt.Errorf("decode transcription response: %s", jsonErrSummary(err))
	}
	call.settle(transcriptionCost(result.Usage))
	for _, l := range result.Languages {
		if code := strings.ToLower(strings.TrimSpace(l.Code)); code != "" {
			detected = append(detected, code)
		}
	}
	return strings.TrimSpace(result.Text), detected, nil
}

// langCodeAliases maps codes the transcription API can return to the ones used for matching.
var langCodeAliases = map[string]string{
	"cmn":     "zh",
	"zh-hans": "zh-cn",
	"zh-sg":   "zh-cn",
	"zh-hant": "zh-tw",
	"zh-hk":   "zh-tw",
}

// langCodeMatches returns which of the two languages a detected code stands for. An exact match
// wins; otherwise the region is ignored, so "zh" matches both zh-CN and zh-TW.
func langCodeMatches(code, idA, idB string) (a, b bool) {
	code = strings.ToLower(strings.TrimSpace(code))
	if alias, ok := langCodeAliases[code]; ok {
		code = alias
	}
	if code == "" {
		return false, false
	}
	if a, b = code == strings.ToLower(idA), code == strings.ToLower(idB); a || b {
		return a, b
	}
	base := baseLangCode(code)
	return base == baseLangCode(idA), base == baseLangCode(idB)
}

// directionResult tells how resolveSpokenLanguage decided.
type directionResult int

const (
	directionFound    directionResult = iota
	directionMismatch                 // the audio is in neither of the two languages
	directionUnknown                  // no language was detected, and the client did not say who spoke
)

// resolveSpokenLanguage decides which of the two selected languages was spoken. The detected
// languages decide when they point to exactly one of them. When nothing was detected, or both
// match (zh-CN and zh-TW, or mixed speech), the speaker sent by the client decides.
func resolveSpokenLanguage(detected []string, myLang, theirLang LangInfo, speaker string) (src, tgt LangInfo, result directionResult) {
	var my, their bool
	for _, code := range detected {
		a, b := langCodeMatches(code, myLang.ID, theirLang.ID)
		my, their = my || a, their || b
	}
	switch {
	case my && !their:
		return myLang, theirLang, directionFound
	case their && !my:
		return theirLang, myLang, directionFound
	case len(detected) > 0 && !my && !their:
		return LangInfo{}, LangInfo{}, directionMismatch
	}
	switch speaker {
	case myLang.ID:
		return myLang, theirLang, directionFound
	case theirLang.ID:
		return theirLang, myLang, directionFound
	}
	return LangInfo{}, LangInfo{}, directionUnknown
}
