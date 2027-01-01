import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { KEPT_MIC_IDLE_MS, acquire, cancelScheduledClose, close, endedEvents, getUserMediaCalls, peekLive, resetKeptMicForTest, scheduleClose } from './keptMic'
import { AUDIO_GLOBALS, endTrack, makeFakeStream, saveGlobals, setupDeferredGetUserMedia } from '../test/audioMocks'
import type { FakeStream } from '../test/audioMocks'

// ページ全体で1つのマイク（docs/speech-flow.md の「マイクの持ち方」）

let restoreGlobals: () => void
let gum: ReturnType<typeof setupDeferredGetUserMedia>

beforeEach(() => {
  restoreGlobals = saveGlobals(AUDIO_GLOBALS)
  resetKeptMicForTest()
  gum = setupDeferredGetUserMedia()
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  restoreGlobals()
})

// track の addEventListener の呼び出しを数える
function spyListeners(stream: FakeStream) {
  return stream.tracks.map(track => vi.spyOn(track, 'addEventListener'))
}

async function acquireWith(index: number, stream: FakeStream = makeFakeStream()) {
  const promise = acquire()
  await gum.calls[index].resolve(stream)
  return promise
}

describe('keptMic', () => {
  it('returns null from peekLive() before acquiring', () => {
    expect(peekLive()).toBeNull()
    expect(getUserMediaCalls()).toBe(0)
  })

  it('returns the same stream from the second time without calling getUserMedia', async () => {
    const stream = makeFakeStream()
    expect(await acquireWith(0, stream)).toBe(stream)
    expect(gum.getUserMedia).toHaveBeenCalledWith({ audio: true })
    expect(peekLive()).toBe(stream)
    expect(peekLive()).toBe(stream)
    expect(gum.getUserMedia).toHaveBeenCalledTimes(1)
    expect(getUserMediaCalls()).toBe(1)
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
  })

  it('stops the old tracks and acquires again when a track has ended', async () => {
    const old = makeFakeStream([{}, {}])
    await acquireWith(0, old)
    endTrack(old.tracks[1])
    expect(peekLive()).toBeNull()
    const next = makeFakeStream()
    expect(await acquireWith(1, next)).toBe(next)
    expect(old.tracks[0].stop).toHaveBeenCalledTimes(1)
    expect(old.tracks[1].stop).toHaveBeenCalledTimes(1)
    expect(peekLive()).toBe(next)
    expect(getUserMediaCalls()).toBe(2)
  })

  it('returns the live stream without calling getUserMedia or stopping the tracks when acquire() is called with a live stream', async () => {
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    expect(await acquire()).toBe(stream)
    expect(gum.getUserMedia).toHaveBeenCalledTimes(1)
    expect(getUserMediaCalls()).toBe(1)
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
    expect(peekLive()).toBe(stream)
  })

  it('acquires again when the stream has no track', async () => {
    await acquireWith(0, makeFakeStream([]))
    expect(peekLive()).toBeNull()
    const next = makeFakeStream()
    expect(await acquireWith(1, next)).toBe(next)
    expect(gum.getUserMedia).toHaveBeenCalledTimes(2)
  })

  it('calls getUserMedia only once for concurrent acquire()', async () => {
    const first = acquire()
    const second = acquire()
    expect(second).toBe(first)
    expect(gum.getUserMedia).toHaveBeenCalledTimes(1)
    const stream = makeFakeStream()
    await gum.calls[0].resolve(stream)
    expect(await first).toBe(stream)
    expect(await second).toBe(stream)
  })

  it('throws the failure and clears pending', async () => {
    const promise = acquire()
    const error = new DOMException('denied', 'NotAllowedError')
    const rejected = expect(promise).rejects.toBe(error)
    await gum.calls[0].reject(error)
    await rejected
    expect(peekLive()).toBeNull()
    // pending が空に戻ったので、次の acquire() は getUserMedia を呼び直す
    const stream = makeFakeStream()
    expect(await acquireWith(1, stream)).toBe(stream)
    expect(gum.getUserMedia).toHaveBeenCalledTimes(2)
  })

  it('adds the ended listener only once to a track for 10 recordings, and once again to a new track', async () => {
    const stream = makeFakeStream()
    const [spy] = spyListeners(stream)
    await acquireWith(0, stream)
    for (let i = 0; i < 10; i++) expect(peekLive()).toBe(stream)
    expect(spy).toHaveBeenCalledTimes(1)
    expect(spy).toHaveBeenCalledWith('ended', expect.any(Function))

    endTrack(stream.tracks[0])
    const next = makeFakeStream()
    const [nextSpy] = spyListeners(next)
    await acquireWith(1, next)
    for (let i = 0; i < 10; i++) expect(peekLive()).toBe(next)
    expect(spy).toHaveBeenCalledTimes(1)
    expect(nextSpy).toHaveBeenCalledTimes(1)
    expect(nextSpy).toHaveBeenCalledWith('ended', expect.any(Function))
  })

  it('records ended in endedEvents without stopping the track', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(1234)
    const stream = makeFakeStream([{}, {}])
    await acquireWith(0, stream)
    endTrack(stream.tracks[1])
    expect(endedEvents()).toEqual([{ at: 1234, track: 1 }])
    expect(stream.tracks[1].stop).not.toHaveBeenCalled()
  })

  it('keeps the last 20 ended events', async () => {
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    for (let i = 0; i < 25; i++) endTrack(stream.tracks[0])
    expect(endedEvents()).toHaveLength(20)
  })

  it('empties the held stream, pending, the count, and the records with resetKeptMicForTest() without stopping the track', async () => {
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    endTrack(stream.tracks[0])
    void acquire()
    resetKeptMicForTest()
    expect(peekLive()).toBeNull()
    expect(getUserMediaCalls()).toBe(0)
    expect(endedEvents()).toEqual([])
    // pending も空なので、次の acquire() は getUserMedia を呼ぶ
    void acquire()
    expect(gum.getUserMedia).toHaveBeenCalledTimes(3)
    expect(stream.tracks[0].stop).toHaveBeenCalledTimes(1)
  })

  it('ignores an acquire() started before resetKeptMicForTest() that succeeds after it (QQ3)', async () => {
    const old = acquire()
    resetKeptMicForTest()
    const stream = makeFakeStream()
    await gum.calls[0].resolve(stream)
    await old
    expect(peekLive()).toBeNull()
    expect(getUserMediaCalls()).toBe(0)
    endTrack(stream.tracks[0])
    expect(endedEvents()).toEqual([])
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
  })

  it('does not let a failure of an acquire() started before the reset touch the new pending (QQ3)', async () => {
    const old = acquire()
    const rejected = expect(old).rejects.toBeDefined()
    resetKeptMicForTest()
    const next = acquire()
    await gum.calls[0].reject(new DOMException('denied', 'NotAllowedError'))
    await rejected
    // reset の後に始めた取得を待っている間なので、同じ Promise を返す
    expect(acquire()).toBe(next)
    const stream = makeFakeStream()
    await gum.calls[1].resolve(stream)
    expect(await next).toBe(stream)
    expect(peekLive()).toBe(stream)
  })

  it('does not record ended of a track watched before the reset (QQ3)', async () => {
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    resetKeptMicForTest()
    endTrack(stream.tracks[0])
    expect(endedEvents()).toEqual([])
  })

  it('puts the stream of an acquire() started after the reset into held as before (QQ3)', async () => {
    void acquire()
    resetKeptMicForTest()
    const stream = makeFakeStream()
    expect(await acquireWith(1, stream)).toBe(stream)
    expect(peekLive()).toBe(stream)
    expect(getUserMediaCalls()).toBe(1)
    endTrack(stream.tracks[0])
    expect(endedEvents()).toHaveLength(1)
  })
})

describe('keptMic: closing', () => {
  it('close() stops every track once, and the next acquire() opens a new one', async () => {
    const stream = makeFakeStream([{}, {}])
    await acquireWith(0, stream)
    close()
    close()
    stream.tracks.forEach(t => expect(t.stop).toHaveBeenCalledTimes(1))
    expect(peekLive()).toBeNull()
    const next = makeFakeStream()
    expect(await acquireWith(1, next)).toBe(next)
    expect(peekLive()).toBe(next)
  })

  it('close() while waiting for getUserMedia closes the stream when it arrives', async () => {
    const promise = acquire()
    close()
    const stream = makeFakeStream()
    await gum.calls[0].resolve(stream)
    await promise
    expect(stream.tracks[0].stop).toHaveBeenCalledTimes(1)
    expect(peekLive()).toBeNull()
  })

  it('keeps the arriving stream when acquire() is called again after close()', async () => {
    void acquire()
    close()
    const second = acquire()
    const stream = makeFakeStream()
    await gum.calls[0].resolve(stream)
    expect(await second).toBe(stream)
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
    expect(peekLive()).toBe(stream)
  })

  it('does not close the next stream because of a close() before a failed acquire()', async () => {
    const promise = acquire()
    close()
    const rejected = expect(promise).rejects.toBeDefined()
    await gum.calls[0].reject(new DOMException('denied', 'NotAllowedError'))
    await rejected
    const stream = makeFakeStream()
    await acquireWith(1, stream)
    expect(peekLive()).toBe(stream)
  })

  it('scheduleClose() closes after KEPT_MIC_IDLE_MS, counted again from the last call', async () => {
    vi.useFakeTimers()
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    scheduleClose()
    vi.advanceTimersByTime(KEPT_MIC_IDLE_MS - 1)
    scheduleClose()
    vi.advanceTimersByTime(KEPT_MIC_IDLE_MS - 1)
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(stream.tracks[0].stop).toHaveBeenCalledTimes(1)
    expect(peekLive()).toBeNull()
  })

  it('cancelScheduledClose() keeps the microphone, and scheduleClose() without a microphone leaves no timer', async () => {
    vi.useFakeTimers()
    scheduleClose()
    expect(vi.getTimerCount()).toBe(0)
    const stream = makeFakeStream()
    await acquireWith(0, stream)
    scheduleClose()
    cancelScheduledClose()
    vi.advanceTimersByTime(KEPT_MIC_IDLE_MS * 2)
    expect(stream.tracks[0].stop).not.toHaveBeenCalled()
  })
})
