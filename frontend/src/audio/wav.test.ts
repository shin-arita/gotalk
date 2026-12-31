import { describe, it, expect, vi, afterEach } from 'vitest'
import { recordingToWav } from './wav'

afterEach(() => { vi.restoreAllMocks() })

function decodesTo(...channels: Float32Array[]) {
  vi.spyOn(OfflineAudioContext.prototype, 'decodeAudioData').mockResolvedValue({
    length: channels[0].length, numberOfChannels: channels.length, getChannelData: (i: number) => channels[i],
  } as unknown as AudioBuffer)
}

const toView = async () => new DataView(await (await recordingToWav(new Blob(['x']))).arrayBuffer())

describe('recordingToWav', () => {
  it('writes 16 kHz, mono, 16-bit PCM', async () => {
    decodesTo(new Float32Array([0, 1, -1, 2]), new Float32Array([0, 0, -1, 2]))
    const view = await toView()
    // Backend の wav_test.go（TestRecordingWAV_Header）と同じ見出し
    const header = String.fromCharCode(...new Uint8Array(view.buffer, 0, 44))
    expect(header).toBe('RIFF\x2c\0\0\0WAVEfmt \x10\0\0\0\x01\0\x01\0\x80\x3e\0\0\0\x7d\0\0\x02\0\x10\0data\x08\0\0\0')
    // 左右の平均。はみ出した値は端にそろえる
    expect([0, 1, 2, 3].map(i => view.getInt16(44 + i * 2, true))).toEqual([0, 16384, -32767, 32767])
  })

  it('cuts everything after 60 seconds', async () => {
    decodesTo(new Float32Array(60 * 16_000 + 1))
    expect((await toView()).byteLength).toBe(1_920_044)
  })
})
