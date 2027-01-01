package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockTransport intercepts the OpenAI calls made through openAIClient.
type mockTransport struct {
	fn func(*http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.fn(req)
}

func setMockTransport(t *testing.T, fn func(*http.Request) (*http.Response, error)) {
	t.Helper()
	orig := openAIClient.Transport
	openAIClient.Transport = &mockTransport{fn: fn}
	t.Cleanup(func() { openAIClient.Transport = orig })
}

func fakeHTTPResponse(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func openAITextResponse(text string) string {
	return fmt.Sprintf(`{"status":"completed","output":[{"content":[{"type":"output_text","text":%s}]}]}`, jsonString(text))
}

func buildInterpretRequestWithTranscript(audioData []byte, myLang, theirLang, speaker, transcript string) (*http.Request, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("audio", "test.wav")
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(audioData); err != nil {
		return nil, err
	}
	for _, kv := range [][2]string{
		{"myLanguage", myLang},
		{"theirLanguage", theirLang},
		{"speaker", speaker},
		{"transcript", transcript},
	} {
		if err := mw.WriteField(kv[0], kv[1]); err != nil {
			return nil, err
		}
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/interpret", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

func buildInterpretRequest(audioData []byte, includeAudio bool, myLang, theirLang string) (*http.Request, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if includeAudio {
		part, err := mw.CreateFormFile("audio", "test.wav")
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(audioData); err != nil {
			return nil, err
		}
	}
	if myLang != "" {
		if err := mw.WriteField("myLanguage", myLang); err != nil {
			return nil, err
		}
	}
	if theirLang != "" {
		if err := mw.WriteField("theirLanguage", theirLang); err != nil {
			return nil, err
		}
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/interpret", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, nil
}

// ─── ttsHandler ──────────────────────────────────────────────────────────────

func TestTTSHandler_MethodNotAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/tts", nil)
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestTTSHandler_NoAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusInternalServerError)
	}
}

func TestTTSHandler_InvalidJSON(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadRequest)
	}
}

func TestTTSHandler_EmptyText(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"  "}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadRequest)
	}
}

func TestTTSHandler_OpenAIError(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("network error")
	})
	req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadGateway)
	}
}

func TestTTSHandler_OpenAINonOKStatus(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
	})
	req := httptest.NewRequest(http.MethodPost, "/api/tts", strings.NewReader(`{"text":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ttsHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadGateway)
	}
}

// ─── translateHandler ────────────────────────────────────────────────────────

func TestTranslateHandler_MethodNotAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/translate", nil)
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestTranslateHandler_NoAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusInternalServerError)
	}
}

func TestTranslateHandler_InvalidJSON(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadRequest)
	}
}

func TestTranslateHandler_EmptyText(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	body := `{"text":"  ","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadRequest)
	}
}

func TestTranslateHandler_TooFewLanguages(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	body := `{"text":"hello","languages":[{"id":"ja","label":"Japanese"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadRequest)
	}
}

func TestTranslateHandler_CallOpenAIError(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("network error")
	})
	body := `{"text":"こんにちは","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadGateway)
	}
}

func TestTranslateHandler_InvalidTranslationJSON(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("not valid json at all")), nil
	})
	body := `{"text":"こんにちは","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusBadGateway)
	}
}

func TestTranslateHandler_LanguageMismatch_Unknown(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		result := `{"sourceLanguage":"unknown","targetLanguage":"","translatedText":"","backTranslation":""}`
		return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
	})
	body := `{"text":"hello","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusUnprocessableEntity)
	}
}

func TestTranslateHandler_LanguageMismatch_NotInLangs(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		result := `{"sourceLanguage":"zh","targetLanguage":"en","translatedText":"Hello","backTranslation":"你好"}`
		return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
	})
	body := `{"text":"你好","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusUnprocessableEntity)
	}
}

func TestTranslateHandler_Success(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		result := `{"sourceLanguage":"ja","targetLanguage":"en","translatedText":"Hello","backTranslation":"こんにちは"}`
		return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
	})
	body := `{"text":"こんにちは","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.SourceLanguage != "ja" || resp.TranslatedText != "Hello" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

// ─── interpretHandler ─────────────────────────────────────────────────────────

func TestInterpretHandler_MethodNotAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/interpret", nil)
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestInterpretHandler_NoAPIKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	req := httptest.NewRequest(http.MethodPost, "/api/interpret", nil)
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d want=%d", rec.Code, http.StatusInternalServerError)
	}
}

func TestInterpretHandler_InvalidMultipart(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req := httptest.NewRequest(http.MethodPost, "/api/interpret", strings.NewReader("not multipart"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_NoAudio(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req, err := buildInterpretRequest(nil, false, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_InvalidMyLanguage(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req, err := buildInterpretRequest(testRecording, true, "not-json", `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_EmptyMyLanguageID(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req, err := buildInterpretRequest(testRecording, true, `{"id":"","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_InvalidTheirLanguage(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, "not-json")
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_EmptyTheirLanguageID(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}

func TestInterpretHandler_TranscriptionTransportError(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("network error")
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

func TestInterpretHandler_NoLanguageAndNoSpeaker(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, `{"languages":[],"text":"こんにちは"}`), nil
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

func TestInterpretHandler_LanguageMismatch(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"zh"}],"text":"你好"}`), nil
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}
}

func TestInterpretHandler_TranslationError(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1:
			return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"ja"}],"text":"こんにちは"}`), nil
		default:
			return nil, fmt.Errorf("openai error")
		}
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

func TestInterpretHandler_InvalidTranslationJSON(t *testing.T) {
	// Translation result is now plain text (not JSON), so "not valid json" is accepted as-is.
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1:
			return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"ja"}],"text":"こんにちは"}`), nil
		default:
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("not valid json")), nil
		}
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "not valid json" {
		t.Errorf("translatedText=%q want %q", resp.TranslatedText, "not valid json")
	}
}

func TestInterpretHandler_Success_MyLangMatch(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1:
			return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"ja"}],"text":"こんにちは"}`), nil
		default:
			result := `{"translatedText":"Hello","backTranslation":"こんにちは"}`
			return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
		}
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.SourceLanguage != "ja" || resp.TargetLanguage != "en" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestInterpretHandler_Success_TheirLangMatch(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1:
			return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"en"}],"text":"Hello"}`), nil
		default:
			result := `{"translatedText":"こんにちは","backTranslation":"Hello"}`
			return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
		}
	})
	req, err := buildInterpretRequest(testRecording, true, `{"id":"ja","label":"Japanese"}`, `{"id":"en","label":"English"}`)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.SourceLanguage != "en" || resp.TargetLanguage != "ja" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

// ─── callOpenAI ──────────────────────────────────────────────────────────────

func TestCallOpenAI_TransportError(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("connection refused")
	})
	_, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "hello")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestCallOpenAI_NonOKStatus(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
	})
	_, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "hello")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestCallOpenAI_InvalidJSON(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, `not json`), nil
	})
	_, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "hello")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestCallOpenAI_EmptyOutput(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, `{"status":"completed","output":[]}`), nil
	})
	_, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "hello")
	if err == nil || !strings.Contains(err.Error(), "empty response") {
		t.Fatalf("err=%v, want the empty response error", err)
	}
}

func TestCallOpenAI_EmptyContent(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, `{"status":"completed","output":[{"content":[]}]}`), nil
	})
	_, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "hello")
	if err == nil || !strings.Contains(err.Error(), "empty response") {
		t.Fatalf("err=%v, want the empty response error", err)
	}
}

func TestCallOpenAI_Success(t *testing.T) {
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("  hello world  ")), nil
	})
	got, err := callOpenAI(context.Background(), "test-key", "gpt-6-luna", "translate this")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello world" {
		t.Fatalf("got=%q want=%q", got, "hello world")
	}
}

// ─── 過剰補正禁止（Anti-correction rules） ────────────────────────────────────

// TestTranslateHandler_PromptForbidsSpeechCorrection verifies that the translate prompt
// instructs the model not to correct or infer proper nouns absent from the input.
// This prevents hallucinations like "でありか新" → "Arida Shin".
// The handler now makes 2 calls (translate + back-translate); we check that the first
// call's prompt contains all anti-correction phrases.
func TestTranslateHandler_PromptForbidsSpeechCorrection(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		result := `{"sourceLanguage":"ja","targetLanguage":"en","translatedText":"I am Japanese and Arika new."}`
		return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
	})
	body := `{"text":"私は日本人でありか新","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) == 0 {
		t.Fatal("no HTTP calls made")
	}
	// The first call is the translation/detect prompt; it must contain all anti-correction phrases.
	firstPrompt := capturedBodies[0]
	for _, phrase := range []string{"Do NOT correct", "speech recognition", "as-is", "STRICT", "NEVER generate"} {
		if !strings.Contains(firstPrompt, phrase) {
			t.Errorf("translate prompt missing anti-correction phrase: %q", phrase)
		}
	}
}

// TestInterpretHandler_TranscriptPath_PromptForbidsSpeechCorrection verifies the same
// anti-correction rules in the interpret handler's client-transcript (fast) path.
// The handler now makes 2 calls (translate + back-translate); the first call's prompt
// must contain all anti-correction phrases.
func TestInterpretHandler_TranscriptPath_PromptForbidsSpeechCorrection(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("I am Japanese and Arita Shin.")), nil
	})
	req, err := buildInterpretRequestWithTranscript(
		testRecording,
		`{"id":"ja","label":"Japanese"}`,
		`{"id":"en","label":"English"}`,
		"ja",
		"私は日本人のありたしんです",
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) == 0 {
		t.Fatal("no HTTP calls made")
	}
	// The first call is the translation prompt; it must contain all anti-correction phrases.
	firstPrompt := capturedBodies[0]
	for _, phrase := range []string{"Do NOT correct", "speech recognition", "as-is", "STRICT", "NEVER generate"} {
		if !strings.Contains(firstPrompt, phrase) {
			t.Errorf("interpret translate prompt missing anti-correction phrase: %q", phrase)
		}
	}
}

// TestInterpretHandler_TranscriptPath_EmptyAudio verifies that the handler accepts a 0-byte
// audio part with a non-empty transcript and a valid speaker, and returns 200 without calling
// transcription.
func TestInterpretHandler_TranscriptPath_EmptyAudio(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	transcriptionCalls := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == transcriptionsURL {
			transcriptionCalls++
			return fakeHTTPResponse(http.StatusOK, `{"languages":[{"code":"ja"}],"text":"x"}`), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("My name is Arita Shin.")), nil
	})
	req, err := buildInterpretRequestWithTranscript(
		[]byte{},
		`{"id":"ja","label":"Japanese"}`,
		`{"id":"en","label":"English"}`,
		"ja",
		"わたしのなまえはありたしんです",
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if transcriptionCalls != 0 {
		t.Fatalf("transcription calls=%d want=0", transcriptionCalls)
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.SourceLanguage != "ja" || resp.TargetLanguage != "en" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

// TestTranslateHandler_HakataStation verifies the proper noun protection path for 博多駅.
// Kagome detects 博多 (place) → placeholder __GT_PROPN_000__; 駅 (common noun) is left for OpenAI to translate.
// OpenAI receives "__GT_PROPN_000__駅はどこですか" and returns "Where is __GT_PROPN_000__ Station?".
// translatedText restores __GT_PROPN_000__ with the romanized form "Hakata" for the English target.
func TestTranslateHandler_HakataStation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1: // translate call: AI translates 駅→Station and returns placeholder intact
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("Where is __GT_PROPN_000__ Station?")), nil
		default: // back-translate call
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__駅はどこですか。")), nil
		}
	})
	body := `{"text":"博多駅はどこですか","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	// translatedText and ttsText: __GT_PROPN_000__ → "Hakata"; 駅 is already translated as "Station" by OpenAI.
	if resp.TranslatedText != "Where is Hakata Station?" {
		t.Errorf("translatedText=%q want %q", resp.TranslatedText, "Where is Hakata Station?")
	}
	if resp.TtsText != "Where is Hakata Station?" {
		t.Errorf("ttsText=%q want %q", resp.TtsText, "Where is Hakata Station?")
	}
}

// TestTranslateHandler_PersonNameKatakana verifies that a person name with a katakana given name
// (e.g. "有田シン") is fully protected. The surname 有田 (固有名詞・人名) and the short katakana
// given name シン are merged into one placeholder so the AI cannot semantically translate シン.
func TestTranslateHandler_PersonNameKatakana(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	var firstPromptBody string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		callCount++
		if callCount == 1 {
			firstPromptBody = string(b)
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("Hello, my name is __GT_PROPN_000__.")), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__です。")), nil
	})
	body := `{"text":"有田シンです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	// シン must not appear raw in the translation prompt — it must be inside a placeholder
	if strings.Contains(firstPromptBody, "シン") {
		t.Errorf("シン appeared raw (unprotected) in translate prompt")
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	// translatedText must contain the romanized name (e.g. "Arita Shin") for the English target.
	if !strings.Contains(resp.TranslatedText, "Shin") {
		t.Errorf("translatedText=%q should contain romanized Shin", resp.TranslatedText)
	}
	// ttsText must contain the romanized given name Shin
	if !strings.Contains(resp.TtsText, "Shin") {
		t.Errorf("ttsText=%q should contain romanized Shin", resp.TtsText)
	}
}

// TestTranslateHandler_DonKihote verifies the proper noun protection path for ドン・キホーテ.
// Kagome detects ドン・キホーテ as 固有名詞・組織 → placeholder __GT_PROPN_000__.
// The mock preserves the placeholder; surface is restored in translatedText.
// Reading ドンキホーテ → romanized "Donkihote" (long vowel ー dropped, oo→o collapsed).
func TestTranslateHandler_DonKihote(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1: // translate call
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__.")), nil
		default: // back-translate call
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__に行きたいです。")), nil
		}
	})
	body := `{"text":"ドン・キホーテに行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "I want to go to Donkihote." {
		t.Errorf("translatedText=%q want romanized Donkihote", resp.TranslatedText)
	}
	if resp.TtsText != "I want to go to Donkihote." {
		t.Errorf("ttsText=%q want romanized Donkihote", resp.TtsText)
	}
}

// TestTranslateHandler_EnglishIntroName verifies that English names following "my name is"
// are passed raw to OpenAI when translating en→ja. Placeholder protection is intentionally
// disabled for this direction because the katakana fallback was producing reversed/garbled names.
func TestTranslateHandler_EnglishIntroName(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		if len(capturedBodies) == 1 {
			result := `{"sourceLanguage":"en","targetLanguage":"ja","translatedText":"私の名前はシン アリタです。"}`
			return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("My name is shin arita.")), nil
	})
	body := `{"text":"my name is shin arita","languages":[{"id":"en","label":"English"},{"id":"ja","label":"Japanese"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) == 0 {
		t.Fatal("no HTTP calls made")
	}
	// The first call must send the name raw — no placeholder for en→ja.
	firstPrompt := capturedBodies[0]
	if strings.Contains(firstPrompt, "__GT_PROPN_000__") {
		t.Errorf("placeholder appeared in translate prompt — English names must not be protected for en→ja")
	}
	if !strings.Contains(firstPrompt, "shin arita") {
		t.Errorf(`"shin arita" should appear raw in translate prompt`)
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "私の名前はシン アリタです。" {
		t.Errorf("translatedText=%q", resp.TranslatedText)
	}
}

// TestTranslateHandler_PlaceholderDropped_RetrySucceeds verifies that when OpenAI drops a
// placeholder in the first translation attempt, the handler retries with a stronger prompt
// and succeeds if the retry includes the placeholder.
func TestTranslateHandler_PlaceholderDropped_RetrySucceeds(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1: // first translate: drops placeholder
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to a station.")), nil
		case 2: // retry translate: includes placeholder; 駅 translated as Station by OpenAI
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__ Station.")), nil
		default: // back-translate
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__駅に行きたいです。")), nil
		}
	})
	body := `{"text":"博多駅に行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if callCount != 3 {
		t.Errorf("expected 3 OpenAI calls (translate + retry + back-translate), got %d", callCount)
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "I want to go to Hakata Station." {
		t.Errorf("translatedText=%q want %q", resp.TranslatedText, "I want to go to Hakata Station.")
	}
}

// TestTranslateHandler_PlaceholderDropped_RetryFails verifies that when both the initial
// translation and the retry drop the placeholder, the handler returns 502.
func TestTranslateHandler_PlaceholderDropped_RetryFails(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to a station.")), nil
	})
	body := `{"text":"博多駅に行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

// TestTranslateHandler_UnknownPlaceholder_RetrySucceeds verifies that when OpenAI adds an
// unknown placeholder to the translation, validation fails and the handler retries once,
// succeeding if the retry output contains only the expected placeholder.
func TestTranslateHandler_UnknownPlaceholder_RetrySucceeds(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		switch len(capturedBodies) {
		case 1: // first translate: adds an unknown placeholder
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__ Station near __GT_PROPN_001__.")), nil
		case 2: // retry translate: only the expected placeholder
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__ Station.")), nil
		default: // back-translate
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__駅に行きたいです。")), nil
		}
	})
	body := `{"text":"博多駅に行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) != 3 {
		t.Errorf("expected 3 OpenAI calls (translate + retry + back-translate), got %d", len(capturedBodies))
	}
	// No placeholder was omitted, so the retry prompt must not claim one was.
	if len(capturedBodies) >= 2 {
		if !strings.Contains(capturedBodies[1], "[CRITICAL RETRY]") {
			t.Errorf("retry prompt should contain [CRITICAL RETRY]")
		}
		if strings.Contains(capturedBodies[1], "omitted the following placeholder") {
			t.Errorf("retry prompt should not list omitted placeholders when none were omitted")
		}
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "I want to go to Hakata Station." {
		t.Errorf("translatedText=%q want %q", resp.TranslatedText, "I want to go to Hakata Station.")
	}
}

// TestTranslateHandler_UnknownPlaceholder_RetryFails verifies that when both the initial
// translation and the retry contain an unknown placeholder, the handler returns 502
// proper_noun_protection_failed.
func TestTranslateHandler_UnknownPlaceholder_RetryFails(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__ Station near __GT_PROPN_001__.")), nil
	})
	body := `{"text":"博多駅に行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
	if callCount != 2 {
		t.Errorf("expected 2 OpenAI calls (translate + retry), got %d", callCount)
	}
	var errResp map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&errResp); err != nil {
		t.Fatal(err)
	}
	if errResp["error"] != "proper_noun_protection_failed" {
		t.Errorf("error=%q want %q", errResp["error"], "proper_noun_protection_failed")
	}
}

// TestTranslateHandler_InputContainsPlaceholderPrefix verifies that when the input text already
// contains "__GT_PROPN_", proper noun protection is skipped and the text is translated through the
// unprotected path (raw text in the prompt, OpenAI JSON response) with HTTP 200.
func TestTranslateHandler_InputContainsPlaceholderPrefix(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		if len(capturedBodies) == 1 {
			result := `{"sourceLanguage":"ja","targetLanguage":"en","translatedText":"__GT_PROPN_000__ is at Hakata Station."}`
			return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__は博多駅にあります。")), nil
	})
	body := `{"text":"__GT_PROPN_000__は博多駅にあります","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) != 2 {
		t.Fatalf("expected 2 OpenAI calls (translate + back-translate), got %d", len(capturedBodies))
	}
	// 博多 must be sent raw, i.e. not replaced with a placeholder.
	if !strings.Contains(capturedBodies[0], "博多駅") {
		t.Errorf("translate prompt should contain the raw input text (unprotected path)")
	}
	var resp TranslateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.SourceLanguage != "ja" || resp.TranslatedText != "__GT_PROPN_000__ is at Hakata Station." {
		t.Errorf("unexpected response: %+v", resp)
	}
}

// TestTranslateHandler_PlaceholderTextFailsValidation verifies that inputs whose placeholder text
// would fail validation (the placeholder joins the surrounding characters) are translated through
// the unprotected path with HTTP 200 instead of failing with proper_noun_protection_failed.
func TestTranslateHandler_PlaceholderTextFailsValidation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	for _, in := range []string{"博多GT_PROPN_1__に行く", "__GT_PROPN博多に行く", "博多_GT_PROPN_000__に行く"} {
		t.Run(in, func(t *testing.T) {
			var capturedBodies []string
			setMockTransport(t, func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				capturedBodies = append(capturedBodies, string(b))
				if len(capturedBodies) == 1 {
					result := `{"sourceLanguage":"ja","targetLanguage":"en","translatedText":"Go to Hakata."}`
					return fakeHTTPResponse(http.StatusOK, openAITextResponse(result)), nil
				}
				return fakeHTTPResponse(http.StatusOK, openAITextResponse("博多へ行ってください。")), nil
			})
			body, _ := json.Marshal(map[string]any{
				"text":      in,
				"languages": []map[string]string{{"id": "ja", "label": "Japanese"}, {"id": "en", "label": "English"}},
			})
			req := httptest.NewRequest(http.MethodPost, "/api/translate", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			translateHandler(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
			}
			if len(capturedBodies) != 2 {
				t.Fatalf("expected 2 OpenAI calls (translate + back-translate), got %d", len(capturedBodies))
			}
			// 博多 must be sent raw, i.e. not replaced with a placeholder.
			if !strings.Contains(capturedBodies[0], "博多") || strings.Contains(capturedBodies[0], "__GT_PROPN_000__") {
				t.Errorf("translate prompt should contain the raw input text (unprotected path)")
			}
			var resp TranslateResponse
			if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
				t.Fatal(err)
			}
			if resp.SourceLanguage != "ja" || resp.TranslatedText != "Go to Hakata." {
				t.Errorf("unexpected response: %+v", resp)
			}
		})
	}
}

// TestInterpretHandler_InputContainsPlaceholderPrefix verifies the same fallback for /api/interpret:
// a transcript containing "__GT_PROPN_" is translated through the unprotected path with HTTP 200.
func TestInterpretHandler_InputContainsPlaceholderPrefix(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		if len(capturedBodies) == 1 {
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__ is at Hakata Station.")), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__は博多駅にあります。")), nil
	})
	req, err := buildInterpretRequestWithTranscript(
		testRecording,
		`{"id":"ja","label":"Japanese"}`,
		`{"id":"en","label":"English"}`,
		"ja",
		"__GT_PROPN_000__は博多駅にあります",
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) != 2 {
		t.Fatalf("expected 2 OpenAI calls (translate + back-translate), got %d", len(capturedBodies))
	}
	if !strings.Contains(capturedBodies[0], "博多駅") {
		t.Errorf("translate prompt should contain the raw input text (unprotected path)")
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "__GT_PROPN_000__ is at Hakata Station." {
		t.Errorf("translatedText=%q", resp.TranslatedText)
	}
	if resp.BackTranslation != "__GT_PROPN_000__は博多駅にあります。" {
		t.Errorf("backTranslation=%q", resp.BackTranslation)
	}
}

// TestTranslateHandler_BackTranslatePlaceholderDropped_RetrySucceeds verifies the retry
// logic applies to the back-translation step as well.
func TestTranslateHandler_BackTranslatePlaceholderDropped_RetrySucceeds(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	callCount := 0
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		callCount++
		switch callCount {
		case 1: // translate: placeholder intact; 駅 translated as Station by OpenAI
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("I want to go to __GT_PROPN_000__ Station.")), nil
		case 2: // back-translate: drops placeholder
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("駅に行きたいです。")), nil
		default: // back-translate retry: placeholder intact
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("__GT_PROPN_000__駅に行きたいです。")), nil
		}
	})
	body := `{"text":"博多駅に行きたいです","languages":[{"id":"ja","label":"Japanese"},{"id":"en","label":"English"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/translate", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	translateHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if callCount != 3 {
		t.Errorf("expected 3 OpenAI calls (translate + back-translate + retry), got %d", callCount)
	}
}

// TestInterpretHandler_EnglishIntroName verifies that English names following "I am" are
// passed raw to OpenAI when translating en→ja. Placeholder protection is intentionally
// disabled for this direction because the katakana fallback was producing reversed/garbled names.
func TestInterpretHandler_EnglishIntroName(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	var capturedBodies []string
	setMockTransport(t, func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		capturedBodies = append(capturedBodies, string(b))
		if len(capturedBodies) == 1 {
			return fakeHTTPResponse(http.StatusOK, openAITextResponse("私は タロ スズキです。")), nil
		}
		return fakeHTTPResponse(http.StatusOK, openAITextResponse("I am taro suzuki.")), nil
	})
	req, err := buildInterpretRequestWithTranscript(
		testRecording,
		`{"id":"en","label":"English"}`,
		`{"id":"ja","label":"Japanese"}`,
		"en",
		"I am taro suzuki",
	)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	interpretHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d want=%d body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(capturedBodies) == 0 {
		t.Fatal("no HTTP calls made")
	}
	// The first call must send the name raw — no placeholder for en→ja.
	firstPrompt := capturedBodies[0]
	if strings.Contains(firstPrompt, "__GT_PROPN_000__") {
		t.Errorf("placeholder appeared in translate prompt — English names must not be protected for en→ja")
	}
	if !strings.Contains(firstPrompt, "taro suzuki") {
		t.Errorf(`"taro suzuki" should appear raw in translate prompt`)
	}
	var resp InterpretResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.TranslatedText != "私は タロ スズキです。" {
		t.Errorf("translatedText=%q", resp.TranslatedText)
	}
}

// gpt-6-luna is a reasoning model: the request turns reasoning off, and an output item without
// text before the message is skipped.
func TestCallOpenAI_ReasoningModel(t *testing.T) {
	for model, want := range map[string]string{defaultModel: "none", "gpt-4o-mini": "", "gpt-4.1": ""} {
		var body struct {
			Reasoning *struct{ Effort string } `json:"reasoning"`
		}
		setMockTransport(t, func(r *http.Request) (*http.Response, error) {
			body.Reasoning = nil
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			return fakeHTTPResponse(http.StatusOK, `{"status":"completed","output":[{"type":"reasoning","content":[]},`+
				`{"type":"message","content":[{"type":"output_text","text":"Hello"}]}]}`), nil
		})
		got, err := callOpenAI(context.Background(), "k", model, "p")
		if err != nil || got != "Hello" {
			t.Fatalf("%s: got=%q err=%v", model, got, err)
		}
		effort := ""
		if body.Reasoning != nil {
			effort = body.Reasoning.Effort
		}
		if effort != want {
			t.Errorf("%s: effort=%q want %q", model, effort, want)
		}
	}
}

func TestCallOpenAI_NoOutputText(t *testing.T) {
	for _, content := range []string{`{"type":"refusal","refusal":"no"}`, `{"type":"output_text","text":" "}`} {
		setMockTransport(t, func(*http.Request) (*http.Response, error) {
			return fakeHTTPResponse(http.StatusOK, `{"status":"completed","output":[{"content":[`+content+`]}]}`), nil
		})
		if _, err := callOpenAI(context.Background(), "k", "m", "p"); err == nil {
			t.Errorf("%s: expected error", content)
		}
	}
}

// TestTranslateHandler_JapaneseChinesePair verifies that, for Japanese and Chinese, a text without
// kana goes to OpenAI language detection instead of being taken as Japanese by proper noun protection.
func TestTranslateHandler_JapaneseChinesePair(t *testing.T) {
	const ja = `{"id":"ja","label":"Japanese"}`
	const cn = `{"id":"zh-CN","label":"Chinese Simplified"}`
	const tw = `{"id":"zh-TW","label":"Chinese Traditional"}`
	const en = `{"id":"en","label":"English"}`
	tests := []struct {
		name, text, langs string
		wantProtected     bool
	}{
		{"simplified, person and place names", "田中先生在东京站", ja + "," + cn, false},
		{"traditional, Chinese first", "田中先生在東京車站", tw + "," + ja, false},
		{"middle dot is not kana", "約翰・田中在東京", ja + "," + tw, false},
		{"Japanese with kana", "田中さんは東京駅にいます", ja + "," + cn, true},
		{"Han only with English stays Japanese", "東京駅", ja + "," + en, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_API_KEY", "test-key")
			var first string
			setMockTransport(t, func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				if first == "" {
					first = string(b)
				}
				return fakeHTTPResponse(http.StatusInternalServerError, "{}"), nil
			})
			postJSON(translateHandler, "/api/translate", `{"text":"`+tt.text+`","languages":[`+tt.langs+`]}`)
			detects := strings.Contains(first, "Candidate languages")
			protects := strings.Contains(first, "__GT_PROPN_000__")
			if detects == tt.wantProtected || protects != tt.wantProtected {
				t.Errorf("detects=%v protects=%v, want protected=%v; first request=%s", detects, protects, tt.wantProtected, first)
			}
		})
	}
}
