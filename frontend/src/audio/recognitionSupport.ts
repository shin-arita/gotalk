// ブラウザの音声認識（SpeechRecognition）を、通訳の画面で使うか（docs/speech-flow.md の「マイクの持ち方」）

// iPhone と iPad か。iPad の Safari は Mac と同じ userAgent を返すので、タッチの点の数で見分ける。
// iPhone と iPad では、Chrome なども中身は WebKit なので、ブラウザの種類は見ない
export function isIOS(): boolean {
  const { userAgent, maxTouchPoints } = navigator
  return /iPhone|iPad|iPod/.test(userAgent) || (/Macintosh/.test(userAgent) && maxTouchPoints > 1)
}

// iPhone と iPad では、音声認識を一度使うと、閉じて開き直したマイクから音が来なくなる（2026年10月の実機の記録）。
// マイクを閉じられるように、音声認識を使わず、録音を Backend で文字に起こす
export function shouldUseRecognition(): boolean {
  if (isIOS()) return false
  const w = window as Window & { SpeechRecognition?: unknown; webkitSpeechRecognition?: unknown }
  return Boolean(w.SpeechRecognition ?? w.webkitSpeechRecognition)
}
