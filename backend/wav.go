package main

import (
	"encoding/binary"
	"errors"
)

// The frontend sends recordings in one form only: a 44-byte WAV header and 16 kHz, mono, 16-bit
// PCM. The length of such audio follows from its size alone, so the cost of a transcription is
// bounded without decoding anything (docs/rate-limit-design.md 5.2).
const (
	wavHeaderBytes      = 44
	recordingSampleRate = 16000
	recordingBytesPerMS = recordingSampleRate * 2 / 1000
	maxRecordingSeconds = 60
	// maxPCMBytes is the most bytes accepted for the samples: 60 seconds (1,920,000 bytes).
	maxPCMBytes = maxRecordingSeconds * recordingSampleRate * 2
)

var errRecordingFormat = errors.New("audio must be 16-bit mono PCM WAV")

// recordingPCM returns the samples of a recording in the form above. The sample rate and the sizes
// written in the header are not used, so a false value cannot change the result.
func recordingPCM(wav []byte) ([]byte, error) {
	if len(wav) < wavHeaderBytes {
		return nil, errRecordingFormat
	}
	u16 := func(at int) uint16 { return binary.LittleEndian.Uint16(wav[at:]) }
	if string(wav[0:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || string(wav[36:40]) != "data" ||
		binary.LittleEndian.Uint32(wav[16:]) != 16 || // the size of the fmt chunk, which fixes the layout
		u16(20) != 1 || u16(22) != 1 || u16(34) != 16 { // PCM, mono, 16-bit
		return nil, errRecordingFormat
	}
	pcm := wav[wavHeaderBytes:]
	if len(pcm) == 0 || len(pcm)%2 != 0 {
		return nil, errRecordingFormat
	}
	return pcm, nil
}

// recordingWAV puts a header made here in front of the samples.
func recordingWAV(pcm []byte) []byte {
	return pcmToWAV(pcm, recordingSampleRate)
}
