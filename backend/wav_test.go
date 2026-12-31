package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// testRecording is a valid recording of 1 ms.
var testRecording = recordingWAV(bytes.Repeat([]byte{1, 2}, 16))

func TestRecordingPCM_RejectsOtherForms(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	change := func(at int, value ...byte) []byte {
		wav := bytes.Clone(testRecording)
		copy(wav[at:], value)
		return wav
	}
	for name, audio := range map[string][]byte{
		"not WAV":          []byte("\x1aE\xdf\xa3 webm data that is longer than a WAV header"),
		"header cut short": testRecording[:43],
		"no samples":       testRecording[:wavHeaderBytes],
		"half a sample":    testRecording[:len(testRecording)-1],
		"compressed":       change(20, 0x55),
		"stereo":           change(22, 2),
		"8-bit":            change(34, 8),
		"longer fmt chunk": change(16, 18),
		"no data chunk":    change(36, 'L', 'I', 'S', 'T'),
	} {
		t.Run(name, func(t *testing.T) {
			failOnOpenAICall(t)
			// The form is checked with and without a transcript.
			for _, transcript := range []string{"", "hello"} {
				rec := httptest.NewRecorder()
				interpretHandler(rec, buildInterpret(t, audio, map[string]string{
					"myLanguage": jaLang, "theirLanguage": enLang, "speaker": "en", "transcript": transcript}))
				assertErrorCode(t, rec, http.StatusBadRequest, codeInvalidRequest)
			}
		})
	}
}

// Empty audio is accepted only with a transcript (TestInterpretHandler_TranscriptPath_EmptyAudio).
func TestInterpret_EmptyAudio(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	failOnOpenAICall(t)
	rec := httptest.NewRecorder()
	interpretHandler(rec, buildInterpret(t, nil, map[string]string{"myLanguage": jaLang, "theirLanguage": enLang}))
	assertErrorCode(t, rec, http.StatusBadRequest, codeInvalidRequest)
}

// The audio sent to OpenAI is the same whatever sample rate and sizes the client declares.
func TestInterpret_IgnoresDeclaredLengthAndRate(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	lie := bytes.Clone(testRecording)
	for _, at := range []int{4, 24, 28, 40} { // RIFF size, sample rate, bytes per second, data size
		binary.LittleEndian.PutUint32(lie[at:], 1)
	}
	for name, audio := range map[string][]byte{"true header": testRecording, "false header": lie} {
		t.Run(name, func(t *testing.T) {
			var sent []byte
			setMockTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != transcriptionsURL {
					return fakeHTTPResponse(http.StatusOK, openAITextResponse("hello")), nil
				}
				file, header, err := r.FormFile("file")
				if err != nil {
					t.Fatal(err)
				}
				if header.Filename != "recording.wav" {
					t.Errorf("filename=%s", header.Filename)
				}
				sent, _ = io.ReadAll(file)
				return fakeHTTPResponse(http.StatusOK, `{"text":"こんにちは","languages":[{"code":"ja"}]}`), nil
			})
			rec := httptest.NewRecorder()
			interpretHandler(rec, buildInterpret(t, audio, map[string]string{"myLanguage": jaLang, "theirLanguage": enLang}))
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if !bytes.Equal(sent, testRecording) {
				t.Errorf("sent %x", sent)
			}
		})
	}
}

func TestRecordingWAV_Header(t *testing.T) {
	want := "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00abcd"
	if got := recordingWAV([]byte("abcd")); string(got) != want {
		t.Errorf("got %q", got)
	}
}
