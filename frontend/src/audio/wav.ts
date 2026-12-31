// 録音を、Backend が受け取るただ1つの形（WAV、16kHz、モノラル、16ビット）に直す（docs/speech-flow.md）。
// 圧縮しないので、大きさだけで長さが決まる。60 秒で 1,920,044 バイト
export const WAV_SAMPLE_RATE = 16_000
export const MAX_RECORDING_SECONDS = 60
const HEADER_BYTES = 44

// ブラウザが録音した形（webm、mp4 など）を開けないときは例外を出す。60 秒を超えた分は切り捨てる
export async function recordingToWav(recording: Blob): Promise<Blob> {
  // decodeAudioData は、この context のサンプルレート（16kHz）に直した音を返す
  const context = new OfflineAudioContext(1, 1, WAV_SAMPLE_RATE)
  const audio = await context.decodeAudioData(await recording.arrayBuffer())
  const samples = Math.min(audio.length, MAX_RECORDING_SECONDS * WAV_SAMPLE_RATE)
  const channels = Array.from({ length: audio.numberOfChannels }, (_, i) => audio.getChannelData(i))

  const view = new DataView(new ArrayBuffer(HEADER_BYTES + samples * 2))
  const text = (at: number, value: string) => [...value].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)))
  text(0, 'RIFF')
  view.setUint32(4, HEADER_BYTES - 8 + samples * 2, true)
  text(8, 'WAVEfmt ')
  view.setUint32(16, 16, true)
  view.setUint16(20, 1, true) // PCM
  view.setUint16(22, 1, true) // モノラル
  view.setUint32(24, WAV_SAMPLE_RATE, true)
  view.setUint32(28, WAV_SAMPLE_RATE * 2, true)
  view.setUint16(32, 2, true)
  view.setUint16(34, 16, true)
  text(36, 'data')
  view.setUint32(40, samples * 2, true)
  for (let i = 0; i < samples; i++) {
    let sum = 0
    for (const channel of channels) sum += channel[i]
    const value = Math.max(-1, Math.min(1, sum / channels.length))
    view.setInt16(HEADER_BYTES + i * 2, Math.round(value * 0x7fff), true)
  }
  return new Blob([view.buffer], { type: 'audio/wav' })
}
