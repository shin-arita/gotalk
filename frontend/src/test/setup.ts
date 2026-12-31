import '@testing-library/jest-dom/vitest'

// jsdom には OfflineAudioContext がない。1 バイトを 1 サンプルの無音として開く代わりのものを置く
// （録音の n バイトは、44 + 2n バイトの WAV になる）。変換そのものは audio/wav.test.ts で確かめる
globalThis.OfflineAudioContext = class {
  decodeAudioData(data: ArrayBuffer) {
    const samples = new Float32Array(data.byteLength)
    return Promise.resolve({ length: samples.length, numberOfChannels: 1, getChannelData: () => samples })
  }
} as unknown as typeof OfflineAudioContext
