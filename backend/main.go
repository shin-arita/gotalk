package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	defaultModel       = "gpt-6-luna"
	openAIResponsesURL = "https://api.openai.com/v1/responses"
)

type LangInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type TranslateRequest struct {
	Text      string     `json:"text"`
	Languages []LangInfo `json:"languages"`
}

type TranslateResponse struct {
	SourceLanguage  string `json:"sourceLanguage"`
	TargetLanguage  string `json:"targetLanguage"`
	TranslatedText  string `json:"translatedText"`
	BackTranslation string `json:"backTranslation"`
	TtsText         string `json:"ttsText"`
}

type InterpretResponse struct {
	Text            string `json:"text"`
	SourceLanguage  string `json:"sourceLanguage"`
	TargetLanguage  string `json:"targetLanguage"`
	TranslatedText  string `json:"translatedText"`
	BackTranslation string `json:"backTranslation"`
	TtsText         string `json:"ttsText"`
}

// ErrorResponse is the body of every error response: a message for people and a code for
// programs (docs/rate-limit-design.md 5.7). The frontend checks "error" for language_mismatch,
// as before, and "code" for the others.
type ErrorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

type TTSRequest struct {
	Text string `json:"text"`
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(ErrorResponse{Error: msg, Code: code})
}

// debugLog writes detailed translation logs only when DEBUG_TRANSLATION=true.
// They include the user's utterance, prompts, and OpenAI responses, so never enable it in production.
func debugLog(format string, args ...interface{}) {
	if os.Getenv("DEBUG_TRANSLATION") == "true" {
		log.Printf("[DEBUG_TRANSLATION] "+format, args...)
	}
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func ttsHandler(w http.ResponseWriter, r *http.Request) {
	const endpoint = "/api/tts"
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	synth, err := newSpeechSynthesizer()
	if err != nil {
		log.Printf("TTS error: %v", err)
		writeError(w, http.StatusInternalServerError, codeInternalError, "service unavailable")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var req TTSRequest
	if err := decodeJSONBody(r, &req); err != nil {
		if isMaxBytesError(err) {
			writeBodyTooLarge(w, endpoint)
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}

	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "text is required")
		return
	}
	if textTooLong(req.Text) {
		writeTextTooLong(w, endpoint)
		return
	}

	release, ok := startOpenAIWork(w, r.Context(), endpoint)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), ttsDeadline)
	defer cancel()
	ctx = withCallBudget(ctx, maxTTSRequestCalls)

	// 呼び出しから音声を受け取り終わるまでの時間を記録する（読み上げの本文は出さない）
	start := time.Now()
	audio, readings, err := synthesizeWhole(ctx, synth, req.Text)
	if err != nil {
		log.Printf("TTS error: %v", err)
		writeUpstreamError(w, ctx, endpoint, err, "tts failed")
		return
	}
	log.Printf("tts: runes=%d bytes=%d openai_ms=%d readings=%d spoken_match=%s", utf8.RuneCountInString(req.Text), len(audio.data),
		time.Since(start).Milliseconds(), readings, spokenMatch(req.Text, audio.spoken))

	w.Header().Set("Content-Type", audio.contentType)
	w.Write(audio.data)
}

// callOpenAI sends a single prompt to the OpenAI Responses API and returns the text output.
// Every call sets max_output_tokens; a response that is not "completed" (for example "incomplete"
// because max_output_tokens was reached) is treated as a failure.
func callOpenAI(ctx context.Context, apiKey, model, prompt string) (string, error) {
	type reasoning struct {
		Effort string `json:"effort"`
	}
	type reqBody struct {
		Model           string     `json:"model"`
		Input           string     `json:"input"`
		Reasoning       *reasoning `json:"reasoning,omitempty"`
		MaxOutputTokens int        `json:"max_output_tokens"`
	}
	type contentItem struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	type outputItem struct {
		Content []contentItem `json:"content"`
	}
	type respBody struct {
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason json.RawMessage `json:"reason"`
		} `json:"incomplete_details"`
		Output []outputItem    `json:"output"`
		Usage  json.RawMessage `json:"usage"`
	}

	body := reqBody{Model: model, Input: prompt, MaxOutputTokens: maxOutputTokens}
	// Without this, a reasoning model spends max_output_tokens on reasoning (its default effort is
	// medium) and may be cut off before the translation. The gpt-4 models reject the parameter.
	if !strings.HasPrefix(model, "gpt-4") {
		body.Reasoning = &reasoning{Effort: "none"}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return "", err
	}

	call, err := beginOpenAICall(ctx, responsesMaxUnits(len(payload), 0, maxOutputTokens))
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, openAIResponsesURL, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := openAIClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Only the error type and code are included, so that the response body never reaches the logs.
		return "", newOpenAIStatusError("OpenAI API returned status", resp)
	}

	var result respBody
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode OpenAI response: %s", jsonErrSummary(err))
	}
	call.settle(responsesCost(result.Usage))

	// Only "completed" proves that the generation finished. Any other status, including a missing,
	// null, or empty one, is a failure (fail closed), so that a partial or malformed output is never
	// used. The log shows the status as "missing" when there is none, and "invalid" when it is not a
	// safe token; the response body and the output text are never logged.
	if result.Status != "completed" {
		reason := "none"
		if result.IncompleteDetails != nil {
			reason = openAIErrorToken(result.IncompleteDetails.Reason)
		}
		status := "invalid"
		switch {
		case result.Status == "":
			status = "missing"
		case openAIErrorTokenRe.MatchString(result.Status):
			status = result.Status
		}
		return "", fmt.Errorf("%w (status=%s reason=%s)", errResponseIncomplete, status, reason)
	}

	// The output may start with items without text (for example a reasoning item), so the first
	// output_text is used. A refusal has no output_text and is a failure.
	for _, item := range result.Output {
		for _, c := range item.Content {
			if c.Type == "output_text" {
				if text := strings.TrimSpace(dropBrokenRunes(c.Text)); text != "" {
					return text, nil
				}
			}
		}
	}
	return "", fmt.Errorf("empty response from OpenAI")
}

// stripOuterQuotes strips surrounding quotes or brackets if OpenAI wraps the text response in them.
func stripOuterQuotes(s string) string {
	s = strings.TrimSpace(s)

	pairs := [][2]string{
		{`"`, `"`},
		{`'`, `'`},
		{"「", "」"},
		{"『", "』"},
		{"“", "”"},
	}

	for _, p := range pairs {
		if strings.HasPrefix(s, p[0]) && strings.HasSuffix(s, p[1]) {
			return strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, p[0]), p[1]))
		}
	}

	return s
}

// extractJSON strips markdown code fences if OpenAI wraps the JSON in them.
func extractJSON(s string) string {
	idx := strings.Index(s, "{")
	if idx < 0 {
		return s
	}
	end := strings.LastIndex(s, "}")
	if end < idx {
		return s
	}
	return s[idx : end+1]
}

func interpretHandler(w http.ResponseWriter, r *http.Request) {
	const endpoint = "/api/interpret"
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		writeError(w, http.StatusInternalServerError, codeInternalError, "service unavailable")
		return
	}
	model := os.Getenv("OPENAI_MODEL")
	if model == "" {
		model = defaultModel
	}

	// The whole body is limited before parsing, and the whole form is kept in memory
	// (maxMemory equals the body limit), so nothing is written to temporary files.
	r.Body = http.MaxBytesReader(w, r.Body, maxInterpretBodyBytes)
	if err := r.ParseMultipartForm(maxInterpretBodyBytes); err != nil {
		if isMaxBytesError(err) {
			writeBodyTooLarge(w, endpoint)
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid multipart form")
		return
	}
	defer r.MultipartForm.RemoveAll()

	file, fileHeader, err := r.FormFile("audio")
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "audio is required")
		return
	}
	defer file.Close()
	if fileHeader.Size > maxAudioBytes {
		writeBodyTooLarge(w, endpoint)
		return
	}

	audioData, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternalError, "failed to read audio")
		return
	}

	if err := checkInterpretFields(r.MultipartForm.Value); err != nil {
		writeBodyTooLarge(w, endpoint)
		return
	}

	// Only supported language IDs are accepted, and the labels come from supportedLanguages.
	myLang, err := decodeLangField(r.PostFormValue("myLanguage"))
	if err != nil || myLang.ID == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid myLanguage")
		return
	}
	theirLang, err := decodeLangField(r.PostFormValue("theirLanguage"))
	if err != nil || theirLang.ID == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid theirLanguage")
		return
	}
	clientMyID, clientTheirID := myLang.ID, theirLang.ID
	myLang, theirLang, ok := resolveLanguagePair(myLang, theirLang)
	if !ok {
		log.Printf("interpret: invalid languages myLang=%s theirLang=%s", logLang(clientMyID), logLang(clientTheirID))
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid languages")
		return
	}
	speaker := r.PostFormValue("speaker")
	clientTranscript := strings.TrimSpace(r.PostFormValue("transcript"))
	if textTooLong(clientTranscript) {
		writeTextTooLong(w, endpoint)
		return
	}
	// The audio is not used when there is a transcript, so it may be empty then.
	var pcm []byte
	if len(audioData) > 0 || clientTranscript == "" {
		if pcm, err = recordingPCM(audioData); err != nil {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
			return
		}
	}

	log.Printf("interpret: myLang=%s theirLang=%s speaker=%s audioMs=%d hasTranscript=%v",
		logLang(myLang.ID), logLang(theirLang.ID), logSpeaker(speaker, myLang, theirLang),
		len(pcm)/recordingBytesPerMS, clientTranscript != "")

	// speaker is optional without a transcript, but when sent it must be one of the two languages.
	if speaker != "" && speaker != myLang.ID && speaker != theirLang.ID {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid speaker")
		return
	}
	if clientTranscript != "" && speaker == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid speaker")
		return
	}

	release, ok := startOpenAIWork(w, r.Context(), endpoint)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), interpretDeadline)
	defer cancel()
	ctx = withCallBudget(ctx, maxInterpretRequestCalls)

	var srcLang, tgtLang LangInfo
	var transcribedText string

	if clientTranscript != "" {
		// Fast path: Web Speech API transcript is available — transcription not needed.
		// Language direction is determined by the speaker field sent from the client.
		srcLang, tgtLang = myLang, theirLang
		if speaker == theirLang.ID {
			srcLang, tgtLang = theirLang, myLang
		}
		transcribedText = clientTranscript
		log.Printf("interpret: transcript runes=%d src=%s tgt=%s", logRunes(transcribedText), logLang(srcLang.ID), logLang(tgtLang.ID))
	} else {
		// Fallback path: no transcript (Web Speech API unavailable) — transcribe the audio. The same
		// call detects the language.
		text, detected, err := callTranscribe(ctx, apiKey, envOr("OPENAI_TRANSCRIBE_MODEL", defaultTranscribeModel),
			recordingWAV(pcm), "recording.wav", []string{myLang.ID, theirLang.ID}, transcribePrompt(myLang, theirLang))
		if err != nil {
			log.Printf("transcription error: %v", err)
			writeUpstreamError(w, ctx, endpoint, err, "transcription failed")
			return
		}
		log.Printf("transcription: detected=%s text runes=%d", logDetectedLangs(detected), logRunes(text))
		if text == "" {
			writeError(w, http.StatusBadGateway, codeUpstreamError, "transcription failed")
			return
		}

		var result directionResult
		srcLang, tgtLang, result = resolveSpokenLanguage(detected, myLang, theirLang, speaker)
		switch result {
		case directionMismatch:
			log.Printf("language_mismatch: detected=%s myLang=%s theirLang=%s", logDetectedLangs(detected), logLang(myLang.ID), logLang(theirLang.ID))
			writeError(w, http.StatusUnprocessableEntity, codeLanguageMismatch, "language_mismatch")
			return
		case directionUnknown:
			log.Printf("language detection failed: no language and no speaker")
			writeError(w, http.StatusBadGateway, codeUpstreamError, "language detection failed")
			return
		}
		transcribedText = text
	}

	var translatedText, backTranslation, ttsText string

	debugLog("受信テキスト: %q", transcribedText)

	// A name after "my name is" is protected only when it stays as it was said. A language that puts the
	// family name first needs the name itself in the prompt (nameOrderFamilyFirst).
	useProtection := (srcLang.ID == "ja" && hasJapaneseChars(transcribedText)) || (givenNameFirst[tgtLang.ID] && hasIntroPatterns(transcribedText))
	extract := extractAllProperNouns
	// Only a Japanese full name (Taro Tanaka) gets a placeholder there, because its form is known.
	if givenNameFirst[srcLang.ID] && !givenNameFirst[tgtLang.ID] && len(latinFullNames(transcribedText)) > 0 {
		useProtection = true
		extract = func(text string) ([]propNounEntry, error) {
			return extractLatinFullNames(text, srcLang.ID, tgtLang.ID), nil
		}
	}

	if useProtection {
		translatedRaw, backTranslationRaw, entries, perr := runProtectedTranslation(
			ctx, apiKey, model,
			transcribedText,
			extract,
			func(placeholderText string) string {
				return translatePrompt(srcLang, tgtLang, placeholderText)
			},
			func(translatedRaw string) string {
				return backTranslatePrompt(srcLang, tgtLang, translatedRaw)
			},
		)
		if perr != nil {
			if strings.Contains(perr.Error(), "proper_noun_protection_failed") {
				log.Printf("interpret: proper noun protection failed: %v", perr)
				writeError(w, http.StatusBadGateway, codeProtectionFailed, "proper_noun_protection_failed")
				return
			}
			if entries == nil {
				// Tokenizer failure: fall through to normal translation below
				log.Printf("WARN: interpret: kagome failed, falling back: %v", perr)
				useProtection = false
			} else {
				log.Printf("interpret: translation error: %v", perr)
				writeUpstreamError(w, ctx, endpoint, perr, "translation failed")
				return
			}
		} else if entries != nil {
			translatedText = restoreForLang(translatedRaw, entries, tgtLang.ID)
			translatedText = stripOuterQuotes(translatedText)
			backTranslation = restoreForLang(backTranslationRaw, entries, srcLang.ID)
			backTranslation = stripOuterQuotes(backTranslation)
			ttsText = restoreWithRomanized(translatedRaw, entries, tgtLang.ID)
			debugLog("プレースホルダ復元後 翻訳結果: %q", translatedText)
			debugLog("プレースホルダ復元後 バックトランスレーション: %q", backTranslation)
		} else {
			// 0 proper nouns extracted — fall through to normal translation
			useProtection = false
		}
	}

	if !useProtection {
		debugLog("固有名詞保護前テキスト: %q", transcribedText)
		debugLog("OpenAI 翻訳対象テキスト: %q", transcribedText)
		translated, err := callOpenAI(ctx, apiKey, model, translatePrompt(srcLang, tgtLang, transcribedText))
		if err != nil {
			log.Printf("OpenAI translation error: %v", err)
			writeUpstreamError(w, ctx, endpoint, err, "translation failed")
			return
		}
		debugLog("OpenAI 翻訳 生レスポンス: %q", translated)
		debugLog("プレースホルダ復元後 翻訳結果: %q", translated)
		debugLog("バックトランスレーション入力: %q", translated)
		translated, bt, err := backTranslateWhole(ctx, apiKey, model, srcLang, tgtLang, transcribedText, translated)
		if err != nil {
			log.Printf("OpenAI back-translation error: %v", err)
			writeUpstreamError(w, ctx, endpoint, err, "translation failed")
			return
		}
		debugLog("バックトランスレーション 生レスポンス: %q", bt)
		debugLog("プレースホルダ復元後 バックトランスレーション: %q", bt)
		translatedText = translated
		translatedText = stripOuterQuotes(translatedText)
		backTranslation = bt
		backTranslation = stripOuterQuotes(backTranslation)
		ttsText = translatedText
	}

	// The translation is from srcLang, and the back-translation from tgtLang.
	translatedText = neutralThai(tgtLang, transcribedText, dropJapaneseTitles(srcLang, transcribedText, translatedText))
	ttsText = neutralThai(tgtLang, transcribedText, dropJapaneseTitles(srcLang, transcribedText, ttsText))
	backTranslation = dropJapaneseTitles(tgtLang, translatedText, backTranslation)

	log.Printf("interpret result: %s -> %s", logLang(srcLang.ID), logLang(tgtLang.ID))

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(InterpretResponse{
		Text:            transcribedText,
		SourceLanguage:  srcLang.ID,
		TargetLanguage:  tgtLang.ID,
		TranslatedText:  translatedText,
		BackTranslation: backTranslation,
		TtsText:         ttsText,
	})
}

// translatePrompt returns the instructions for translating text from src into tgt.
func translatePrompt(src, tgt LangInfo, text string) string {
	return fmt.Sprintf(
		"You are translating the exact text confirmed by the user on screen.\n"+
			"Do NOT correct, normalize, infer, or rewrite the input — even if it looks like a speech recognition error.\n\n"+
			"Translate the following %s text into %s (%s).\n"+
			"Return ONLY the translated text. No JSON, no markdown, no explanation.\n\n"+
			"Rules:\n"+
			"- "+wholeTextRule+"\n"+
			"- STRICT: Translate the input text exactly as written. Do NOT fix typos, garbled text, or apparent speech recognition mistakes.\n"+
			"- NEVER generate proper nouns (names, places, etc.) not explicitly present in the input.\n"+
			"- If the input is unnatural or garbled, translate it as-is without attempting to repair it.\n"+
			"- %s\n"+
			"- %s\n"+
			"- Placeholder は変更・削除・分割・翻訳せず、完全一致で保持すること。\n\n"+
			"Text: %q",
		src.Label, tgt.Label, tgt.ID, properNounRule+fromJapaneseRule(src)+nameFormRule(tgt), nameOrderRule(src.ID, tgt.ID)+personRule(src, tgt), text,
	)
}

// backTranslatePrompt returns the instructions for translating text, a translation from src into
// tgt, back into src.
func backTranslatePrompt(src, tgt LangInfo, text string) string {
	return fmt.Sprintf(
		"Back-translate the following %s text into %s (%s).\n"+
			"Return ONLY the back-translated text. No JSON, no markdown, no explanation.\n\n"+
			"- %s\n"+
			"- Placeholder は変更・削除・分割・翻訳せず、完全一致で保持すること。\n\n"+
			"Text: %q",
		tgt.Label, src.Label, src.ID, backNameOrderRule(src.ID, tgt.ID)+personRule(tgt, src), text,
	)
}

func translateHandler(w http.ResponseWriter, r *http.Request) {
	const endpoint = "/api/translate"
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		log.Println("OPENAI_API_KEY is not set")
		writeError(w, http.StatusInternalServerError, codeInternalError, "translation service unavailable")
		return
	}

	model := os.Getenv("OPENAI_MODEL")
	if model == "" {
		model = defaultModel
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	var req TranslateRequest
	if err := decodeJSONBody(r, &req); err != nil {
		if isMaxBytesError(err) {
			writeBodyTooLarge(w, endpoint)
			return
		}
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid request body")
		return
	}

	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "text is required")
		return
	}
	if textTooLong(req.Text) {
		writeTextTooLong(w, endpoint)
		return
	}
	if len(req.Languages) != 2 {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "two languages are required")
		return
	}
	// Only supported language IDs are accepted, and the labels come from supportedLanguages.
	lang0, lang1, ok := resolveLanguagePair(req.Languages[0], req.Languages[1])
	if !ok {
		log.Printf("translate: invalid languages lang0=%s lang1=%s", logLang(req.Languages[0].ID), logLang(req.Languages[1].ID))
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "invalid languages")
		return
	}

	release, ok := startOpenAIWork(w, r.Context(), endpoint)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), translateDeadline)
	defer cancel()
	ctx = withCallBudget(ctx, maxTranslateRequestCalls)

	log.Printf("translate: text runes=%d lang0=%s lang1=%s", logRunes(req.Text), logLang(lang0.ID), logLang(lang1.ID))
	debugLog("受信テキスト: %q", req.Text)

	// Determine if protection path applies
	jaInCandidates := lang0.ID == "ja" || lang1.ID == "ja"
	hasJaChars := hasJapaneseChars(req.Text)
	if lang0.ID == "zh-CN" || lang0.ID == "zh-TW" || lang1.ID == "zh-CN" || lang1.ID == "zh-TW" {
		// Han characters alone may be Chinese, so only kana tells Japanese from it.
		// Without kana, OpenAI determines the language on the normal path.
		hasJaChars = hasKana(req.Text)
	}
	// An English name is protected only when it stays as it was said (see interpretHandler).
	useProtection := (jaInCandidates && hasJaChars) || (givenNameFirst[lang0.ID] && givenNameFirst[lang1.ID] && hasIntroPatterns(req.Text))
	extract := extractAllProperNouns
	// A Japanese full name (Taro Tanaka) in an English text gets a placeholder too, when the text is plainly
	// English and the other language is not written in Latin letters. OpenAI determines the language of any
	// other text, which may be neither of the two.
	tgtOfEnglish := ""
	if lang0.ID == "en" {
		tgtOfEnglish = lang1.ID
	} else if lang1.ID == "en" {
		tgtOfEnglish = lang0.ID
	}
	latinNames := tgtOfEnglish != "" && tgtOfEnglish != "vi" && !givenNameFirst[tgtOfEnglish] &&
		isPlainlyEnglish(req.Text) && len(latinFullNames(req.Text)) > 0
	if latinNames {
		useProtection = true
		extract = func(text string) ([]propNounEntry, error) {
			return extractLatinFullNames(text, "en", tgtOfEnglish), nil
		}
	}

	var srcLang, tgtLang LangInfo
	var translatedText, backTranslation, ttsText string

	if useProtection {
		// sourceLanguage determined here, not by OpenAI: Japanese for Japanese text, and English for
		// "my name is" and for a Japanese name in Latin letters
		spoken := "en"
		if jaInCandidates && !latinNames {
			spoken = "ja"
		}
		srcLang, tgtLang = lang0, lang1
		if lang1.ID == spoken {
			srcLang, tgtLang = lang1, lang0
		}

		translatedRaw, backTranslationRaw, entries, perr := runProtectedTranslation(
			ctx, apiKey, model,
			req.Text,
			extract,
			func(placeholderText string) string {
				return translatePrompt(srcLang, tgtLang, placeholderText)
			},
			func(translatedRaw string) string {
				return backTranslatePrompt(srcLang, tgtLang, translatedRaw)
			},
		)
		if perr != nil {
			if strings.Contains(perr.Error(), "proper_noun_protection_failed") {
				log.Printf("translate: proper noun protection failed: %v", perr)
				writeError(w, http.StatusBadGateway, codeProtectionFailed, "proper_noun_protection_failed")
				return
			}
			if entries == nil {
				// Tokenizer failure: fall through to normal translation
				log.Printf("WARN: translate: kagome failed, falling back: %v", perr)
				useProtection = false
			} else {
				log.Printf("translate: translation error: %v", perr)
				writeUpstreamError(w, ctx, endpoint, perr, "translation failed")
				return
			}
		} else if entries != nil {
			translatedText = restoreForLang(translatedRaw, entries, tgtLang.ID)
			translatedText = stripOuterQuotes(translatedText)
			backTranslation = restoreForLang(backTranslationRaw, entries, srcLang.ID)
			backTranslation = stripOuterQuotes(backTranslation)
			ttsText = restoreWithRomanized(translatedRaw, entries, tgtLang.ID)
			debugLog("プレースホルダ復元後 翻訳結果: %q", translatedText)
			debugLog("プレースホルダ復元後 バックトランスレーション: %q", backTranslation)
		} else {
			// 0 proper nouns — fall through to normal translation
			useProtection = false
		}
	}

	if !useProtection {
		debugLog("固有名詞保護前テキスト: %q", req.Text)
		debugLog("OpenAI 翻訳対象テキスト: %q", req.Text)
		// Normal path: OpenAI detects language and translates
		detectPrompt := fmt.Sprintf(
			"You are translating the exact text confirmed by the user on screen.\n"+
				"Do NOT correct, normalize, infer, or rewrite the input — even if it looks like a speech recognition error.\n\n"+
				"Input text: %q\n"+
				"Candidate languages: %q (%s) and %q (%s)\n\n"+
				"Instructions:\n"+
				"1. Determine whether the input text is written in one of the two candidate languages.\n"+
				"   - If yes, assign that language ID to sourceLanguage.\n"+
				"   - If no (the text is in a different language or unrecognisable), set sourceLanguage to \"unknown\" and leave the other fields empty.\n"+
				"2. If sourceLanguage is known, translate the input to the other candidate language. Assign to translatedText.\n\n"+
				"Rules:\n"+
				"- "+wholeTextRule+"\n"+
				"- STRICT: Translate the input text exactly as written. Do NOT fix typos, garbled text, or apparent speech recognition mistakes.\n"+
				"- NEVER generate proper nouns (names, places, etc.) not explicitly present in the input. Example: 'でありか新' must NOT become 'Arida Shin' — translate those exact characters as-is.\n"+
				"- If the input is unnatural or garbled, translate it as-is without attempting to repair it.\n"+
				"- "+properNounRule+fromJapaneseRule(lang0, lang1)+nameFormRule(lang0, lang1)+"\n"+
				"- "+pairNameOrderRule(lang0.ID, lang1.ID)+pairPersonRule(lang0, lang1)+"\n"+
				"- Do NOT force the input into a candidate language if it clearly belongs to neither.\n"+
				"- Use language IDs (not labels) for sourceLanguage and targetLanguage.\n"+
				"- Return ONLY a single-line JSON object. No markdown, no code block, no explanation.\n\n"+
				`Output: {"sourceLanguage":"","targetLanguage":"","translatedText":""}`,
			req.Text,
			lang0.ID, lang0.Label,
			lang1.ID, lang1.Label,
		)

		raw, err := callOpenAI(ctx, apiKey, model, detectPrompt)
		if err != nil {
			log.Printf("OpenAI error: %v", err)
			writeUpstreamError(w, ctx, endpoint, err, "translation failed")
			return
		}
		debugLog("OpenAI 翻訳 生レスポンス: %q", raw)

		type detectResult struct {
			SourceLanguage string `json:"sourceLanguage"`
			TargetLanguage string `json:"targetLanguage"`
			TranslatedText string `json:"translatedText"`
		}
		var dr detectResult
		if err := json.Unmarshal([]byte(extractJSON(raw)), &dr); err != nil {
			log.Printf("JSON parse error: %s (response runes=%d)", jsonErrSummary(err), logRunes(raw))
			writeError(w, http.StatusBadGateway, codeUpstreamError, "translation failed")
			return
		}

		log.Printf("detect result: %s -> %s", logLang(dr.SourceLanguage), logLang(dr.TargetLanguage))

		if dr.SourceLanguage == "unknown" || (dr.SourceLanguage != lang0.ID && dr.SourceLanguage != lang1.ID) {
			log.Printf("language_mismatch: text runes=%d lang0=%s lang1=%s detected=%s", logRunes(req.Text), logLang(lang0.ID), logLang(lang1.ID), logLang(dr.SourceLanguage))
			writeError(w, http.StatusUnprocessableEntity, codeLanguageMismatch, "language_mismatch")
			return
		}

		// Determine src/tgt from detected source
		if dr.SourceLanguage == lang0.ID {
			srcLang, tgtLang = lang0, lang1
		} else {
			srcLang, tgtLang = lang1, lang0
		}

		debugLog("プレースホルダ復元後 翻訳結果: %q", dr.TranslatedText)
		// Back-translate
		debugLog("バックトランスレーション入力: %q", dr.TranslatedText)
		translated, bt, err := backTranslateWhole(ctx, apiKey, model, srcLang, tgtLang, req.Text, dr.TranslatedText)
		if err != nil {
			log.Printf("OpenAI back-translation error: %v", err)
			writeUpstreamError(w, ctx, endpoint, err, "translation failed")
			return
		}
		debugLog("バックトランスレーション 生レスポンス: %q", bt)
		debugLog("プレースホルダ復元後 バックトランスレーション: %q", bt)

		translatedText = translated
		translatedText = stripOuterQuotes(translatedText)
		backTranslation = bt
		backTranslation = stripOuterQuotes(backTranslation)
		ttsText = translatedText
	}

	// The translation is from srcLang, and the back-translation from tgtLang.
	translatedText = neutralThai(tgtLang, req.Text, dropJapaneseTitles(srcLang, req.Text, translatedText))
	ttsText = neutralThai(tgtLang, req.Text, dropJapaneseTitles(srcLang, req.Text, ttsText))
	backTranslation = dropJapaneseTitles(tgtLang, translatedText, backTranslation)

	log.Printf("translate result: %s -> %s", logLang(srcLang.ID), logLang(tgtLang.ID))

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(TranslateResponse{
		SourceLanguage:  srcLang.ID,
		TargetLanguage:  tgtLang.ID,
		TranslatedText:  translatedText,
		BackTranslation: backTranslation,
		TtsText:         ttsText,
	})
}

// HTTP server settings (docs/rate-limit-design.md 5.10). WriteTimeout is longer than the
// longest request deadline (interpretDeadline and photoDeadline), and shutdownTimeout is shorter than the
// stop_grace_period of the backend service in docker-compose.yml (30s).
const (
	serverReadHeaderTimeout = 10 * time.Second
	serverReadTimeout       = 30 * time.Second
	serverWriteTimeout      = 90 * time.Second
	serverIdleTimeout       = 60 * time.Second
	serverMaxHeaderBytes    = 16 << 10
	shutdownTimeout         = 25 * time.Second
)

// newMux returns the routes. /health is never limited; every endpoint that uses OpenAI is.
func newMux(l *limiter) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/api/tts", l.guard("/api/tts", ttsHandler))
	mux.HandleFunc("/api/interpret", l.guard("/api/interpret", interpretHandler))
	mux.HandleFunc("/api/translate", l.guard("/api/translate", translateHandler))
	mux.HandleFunc("/api/photo", l.guard("/api/photo", photoHandler))
	return mux
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
		MaxHeaderBytes:    serverMaxHeaderBytes,
	}
}

// runServer serves srv until ctx is done, then shuts it down gracefully: in-flight requests get
// up to timeout to finish, after which the remaining connections are closed.
func runServer(ctx context.Context, srv *http.Server, serve func() error, timeout time.Duration) error {
	errCh := make(chan error, 1)
	go func() { errCh <- serve() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Println("Shutting down server")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown did not finish (%v); closing connections", err)
		srv.Close()
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	settings, err := loadLimitSettings()
	if err != nil {
		log.Fatalf("invalid settings: %v", err)
	}
	if err := checkPricedModels(); err != nil {
		log.Fatalf("invalid settings: %v", err)
	}
	gate, err := newStagingGate(time.Now)
	if err != nil {
		log.Fatalf("invalid settings: %v", err)
	}
	srv := newServer(":8080", gate.wrap(newMux(newLimiter(settings, time.Now))))
	log.Println("Starting server on :8080")
	if err := runServer(ctx, srv, srv.ListenAndServe, shutdownTimeout); err != nil {
		log.Fatal(err)
	}
}
