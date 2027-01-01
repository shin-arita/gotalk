// ページ全体で1つのマイク（stream）を持つ（docs/speech-flow.md の「マイクの持ち方」）。
// 会話が続いている間は開いたまま使い回し、KEPT_MIC_IDLE_MS の間使わなければ閉じる（scheduleClose()）。
// 裏に回したとき、ページや通訳の画面を離れるときは、すぐ閉じる（close()）。いつ呼ぶかは通訳の画面が決める。
// この stream の track の stop() を呼ぶのは、このファイルの中だけ。アプリのどこからも、このファイルの外で
// stop() を呼ばず、enabled も変えず、listener も付けない

// 診断に残す、track の ended の記録の数
const MAX_ENDED_EVENTS = 20

// 録音も読み上げもしていない時間がこれだけ続いたら、マイクを閉じる（ミリ秒）。短すぎると、会話の途中で相手の返事を
// 待つ間に閉じて、次の録音のたびに開き直しの待ちとマイクのお知らせが出る
export const KEPT_MIC_IDLE_MS = 30_000

export interface KeptMicEndedEvent {
  at: number
  // stream の中の track の番号（0 から）
  track: number
}

let held: MediaStream | null = null
let pending: Promise<MediaStream> | null = null
// getUserMedia を待っている間に close() が呼ばれたか。届いた stream をすぐ閉じる
let closeOnArrival = false
let idleTimer: ReturnType<typeof setTimeout> | null = null
let getUserMediaCallCount = 0
let endedEventList: KeptMicEndedEvent[] = []
// ended の listener を付けた track（同じ track に2回付けない）
let watchedTracks = new WeakSet<MediaStreamTrack>()
// resetKeptMicForTest() で増やす世代の番号。reset の前に始めた取得の完了と、reset の前に付けた listener の出来事を、
// reset の後の状態に反映しないために使う（本番では reset を呼ばないので、ずっと 0 のまま）
let generation = 0

// 持っている stream に track が1つ以上あり、どれも ended でなければ、その stream を返す（同期）。それ以外は null
export function peekLive(): MediaStream | null {
  if (!held) return null
  const tracks = held.getTracks()
  if (tracks.length === 0 || tracks.some(t => t.readyState === 'ended')) return null
  return held
}

// ended の見張りは、ここだけが持つ。track は止めず、記録だけを残す（次の peekLive() が null になるので、
// 次の録音の開始で acquire() が取り直す）
const watchEnded = (stream: MediaStream) => {
  const watchedGeneration = generation
  stream.getTracks().forEach((track, i) => {
    if (watchedTracks.has(track)) return
    watchedTracks.add(track)
    track.addEventListener('ended', () => {
      if (generation !== watchedGeneration) return
      endedEventList.push({ at: Date.now(), track: i })
      if (endedEventList.length > MAX_ENDED_EVENTS) endedEventList.shift()
    })
  })
}

// マイクを取得する。getUserMedia を待っている間の要求には、同じ Promise を返す（2回 getUserMedia を呼ばない）。
// 使える stream を持っていれば、getUserMedia を呼ばずにそれを返す（古い stream を開いたまま上書きしないための守り。
// 今の経路では、セッションは peekLive() が null のときだけ呼ぶ）。失敗は呼び出し元にそのまま投げる
export function acquire(): Promise<MediaStream> {
  if (pending) {
    // 待っている間に閉じることになっていても、新しい録音が使うので閉じない
    closeOnArrival = false
    return pending
  }
  const live = peekLive()
  if (live) return Promise.resolve(live)
  if (held) {
    // 持っている stream は使えない（track がない、ended がある）。ended の track に stop() を呼んでも害はない
    held.getTracks().forEach(t => t.stop())
    held = null
  }
  closeOnArrival = false
  getUserMediaCallCount += 1
  const requestGeneration = generation
  const request = navigator.mediaDevices.getUserMedia({ audio: true })
    .then((stream) => {
      // reset の後に届いた取得は、held に入れず、見張りもしない（テストの中だけの話なので、stream は止めない）
      if (generation !== requestGeneration) return stream
      if (closeOnArrival) {
        // 待っている間に離れた（裏に回した、戻った）。開いたままにしない。待っていた録音は中断されている
        stream.getTracks().forEach(t => t.stop())
        return stream
      }
      held = stream
      watchEnded(stream)
      return stream
    })
    .finally(() => {
      if (generation !== requestGeneration) return
      if (pending === request) pending = null
    })
  pending = request
  return request
}

// 閉じるまでの時間を数えるのをやめる（録音や読み上げを始めるとき）
export function cancelScheduledClose(): void {
  if (idleTimer === null) return
  clearTimeout(idleTimer)
  idleTimer = null
}

// マイクをすぐ閉じる（冪等）。getUserMedia を待っている間なら、届いた stream を閉じる。次の録音は acquire() で開き直す
export function close(): void {
  cancelScheduledClose()
  if (pending) closeOnArrival = true
  const stream = held
  held = null
  stream?.getTracks().forEach(t => t.stop())
}

// KEPT_MIC_IDLE_MS の後に閉じる。呼び直すと、そこから数え直す
export function scheduleClose(): void {
  cancelScheduledClose()
  if (!held && !pending) return
  idleTimer = setTimeout(close, KEPT_MIC_IDLE_MS)
}

// getUserMedia を呼んだ回数（診断とテストのため）
export function getUserMediaCalls(): number {
  return getUserMediaCallCount
}

// track の ended の記録（新しいものが後ろ。最大 20 件）
export function endedEvents(): KeptMicEndedEvent[] {
  return endedEventList.map(e => ({ ...e }))
}

// テストのためだけ。持っている stream、待っている Promise、回数、記録を空にする（track は止めない）。本番のコードからは呼ばない
export function resetKeptMicForTest(): void {
  cancelScheduledClose()
  closeOnArrival = false
  held = null
  pending = null
  getUserMediaCallCount = 0
  endedEventList = []
  watchedTracks = new WeakSet()
  generation += 1
}
