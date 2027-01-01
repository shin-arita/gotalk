import { describe, it, expect } from 'vitest'
import { MESSAGES, getLocalizedMessage } from './messages'
import type { MessageKey } from './messages'
import { LANGUAGES } from './languages'

describe('getLocalizedMessage', () => {
  it('joins the messages of the two languages in the selected order with a blank line', () => {
    expect(getLocalizedMessage('generic_error', 'ja', 'en')).toBe(
      'エラーが発生しました\nもう一度お試しください\n\nAn error occurred. Please try again.',
    )
    expect(getLocalizedMessage('generic_error', 'en', 'ja')).toBe(
      'An error occurred. Please try again.\n\nエラーが発生しました\nもう一度お試しください',
    )
    expect(getLocalizedMessage('recording_too_long', 'th', 'vi')).toBe(
      'การบันทึกเสียงยาวเกินไป กรุณาพูดเป็นช่วงสั้น ๆ\n\nBản ghi âm quá dài. Vui lòng nói ngắn gọn từng đoạn.',
    )
  })

  it('uses English for a language without a message', () => {
    expect(getLocalizedMessage('upstream_busy', 'fr', 'ja')).toBe(
      'The service is busy. Please try again later.\n\n混み合っています\nしばらくしてからお試しください',
    )
    expect(getLocalizedMessage('upstream_busy', 'ko', 'toString')).toBe(
      '혼잡합니다. 잠시 후 다시 시도해 주세요.\n\nThe service is busy. Please try again later.',
    )
  })

  it('shows only the selected language when one language is selected', () => {
    expect(getLocalizedMessage('timeout', 'ja')).toBe('処理に時間がかかっています\nもう一度お試しください')
    expect(getLocalizedMessage('timeout', undefined, 'vi')).toBe('Quá trình xử lý mất quá nhiều thời gian. Vui lòng thử lại.')
  })

  it('shows English when no language is selected', () => {
    expect(getLocalizedMessage('timeout')).toBe('Processing is taking too long. Please try again.')
    expect(getLocalizedMessage('timeout', '', '')).toBe('Processing is taking too long. Please try again.')
  })

  it('builds the TTS message from TTS_MAX_CHARS', () => {
    expect(getLocalizedMessage('tts_too_long', 'ja', 'en')).toBe(
      'この翻訳は長すぎます\n読み上げは500文字までです\n\nThis translation is too long to be read aloud (up to 500 characters).',
    )
  })

  it('uses U+2019 in the English request timeout message', () => {
    expect(MESSAGES.request_timeout.en).toBe('The translation didn’t work. Please try again.')
  })

  it('has the recording start failure messages (ja without a period, the others with one)', () => {
    expect(getLocalizedMessage('recording_start_failed', 'ja', 'en')).toBe(
      'うまく録音を始められませんでした\nもう一度お願いします\n\nRecording could not be started. Please try again.',
    )
    expect(MESSAGES.recording_start_failed).toEqual({
      'ja':    'うまく録音を始められませんでした\nもう一度お願いします',
      'en':    'Recording could not be started. Please try again.',
      'zh-CN': '未能开始录音，请再试一次。',
      'zh-TW': '無法開始錄音，請再試一次。',
      'ko':    '녹음을 시작하지 못했습니다. 다시 시도해 주세요.',
      'th':    'ไม่สามารถเริ่มบันทึกเสียงได้ กรุณาลองอีกครั้ง',
      'vi':    'Không thể bắt đầu ghi âm. Vui lòng thử lại.',
    })
  })

  it('has the recording failure messages (ja without a period, the others with one)', () => {
    expect(getLocalizedMessage('recording_failed', 'ja', 'en')).toBe(
      'うまく録音できませんでした\nもう一度お願いします\n\nRecording failed. Please try again.',
    )
    expect(MESSAGES.recording_failed).toEqual({
      'ja':    'うまく録音できませんでした\nもう一度お願いします',
      'en':    'Recording failed. Please try again.',
      'zh-CN': '录音失败，请再试一次。',
      'zh-TW': '錄音失敗，請再試一次。',
      'ko':    '녹음하지 못했습니다. 다시 시도해 주세요.',
      'th':    'ไม่สามารถบันทึกเสียงได้ กรุณาลองอีกครั้ง',
      'vi':    'Không thể ghi âm. Vui lòng thử lại.',
    })
  })

  it('has the microphone no audio messages (ja without a period, the others with one)', () => {
    expect(getLocalizedMessage('microphone_no_audio', 'ja', 'en')).toBe(
      'マイクの音を受け取れませんでした\nブラウザを一度終了してから開き直してください\n\nThe microphone audio could not be received. Please close the browser completely and open it again.',
    )
    expect(MESSAGES.microphone_no_audio).toEqual({
      'ja':    'マイクの音を受け取れませんでした\nブラウザを一度終了してから開き直してください',
      'en':    'The microphone audio could not be received. Please close the browser completely and open it again.',
      'zh-CN': '未能接收到麦克风的声音。请完全关闭浏览器后重新打开。',
      'zh-TW': '無法接收麥克風的聲音。請完全關閉瀏覽器後重新開啟。',
      'ko':    '마이크 소리를 받지 못했습니다. 브라우저를 완전히 종료한 후 다시 열어 주세요.',
      'th':    'ไม่ได้รับเสียงจากไมโครโฟน กรุณาปิดเบราว์เซอร์ให้สนิทแล้วเปิดใหม่อีกครั้ง',
      'vi':    'Không nhận được âm thanh từ micrô. Vui lòng đóng hẳn trình duyệt rồi mở lại.',
    })
  })

  it('has the language unclear messages', () => {
    expect(getLocalizedMessage('language_unclear', 'ja', 'en')).toBe(
      '言語を聞き取れませんでした\nもう一度お話しください\n\nLanguage unclear. Please speak again.',
    )
  })

  it('has the photo translation messages (ja without a period, the others with one, th without one)', () => {
    expect(MESSAGES.no_text_found).toEqual({
      'ja':    '写真から文字を読み取れませんでした',
      'en':    'No text could be read from the photo.',
      'zh-CN': '无法从照片中读取文字。',
      'zh-TW': '無法從照片中讀取文字。',
      'ko':    '사진에서 글자를 읽을 수 없었습니다.',
      'th':    'ไม่สามารถอ่านข้อความจากรูปภาพได้',
      'vi':    'Không thể đọc chữ từ ảnh.',
    })
    expect(MESSAGES.photo_too_much_text).toEqual({
      'ja':    '写真の文字が多すぎます\n訳したいところを撮り直してください',
      'en':    'The photo has too much text. Please retake just the part you want translated.',
      'zh-CN': '照片中的文字太多。请只拍摄需要翻译的部分。',
      'zh-TW': '照片中的文字太多。請只拍攝需要翻譯的部分。',
      'ko':    '사진에 글자가 너무 많습니다. 번역할 부분만 다시 찍어 주세요.',
      'th':    'รูปภาพมีข้อความมากเกินไป กรุณาถ่ายใหม่เฉพาะส่วนที่ต้องการแปล',
      'vi':    'Ảnh có quá nhiều chữ. Vui lòng chụp lại phần bạn muốn dịch.',
    })
    expect(MESSAGES.photo_load_failed).toEqual({
      'ja':    '写真を開けませんでした\n別の写真でお試しください',
      'en':    'The photo could not be opened. Please try another photo.',
      'zh-CN': '无法打开照片，请换一张照片再试。',
      'zh-TW': '無法開啟照片，請換一張照片再試一次。',
      'ko':    '사진을 열 수 없습니다. 다른 사진으로 다시 시도해 주세요.',
      'th':    'ไม่สามารถเปิดรูปภาพได้ กรุณาลองใช้รูปภาพอื่น',
      'vi':    'Không thể mở ảnh. Vui lòng thử ảnh khác.',
    })
    expect(MESSAGES.photo_too_large).toEqual({
      'ja':    '写真が大きすぎます\n別の写真でお試しください',
      'en':    'The photo is too large. Please try another photo.',
      'zh-CN': '照片太大，请换一张照片再试。',
      'zh-TW': '照片太大，請換一張照片再試一次。',
      'ko':    '사진이 너무 큽니다. 다른 사진으로 다시 시도해 주세요.',
      'th':    'รูปภาพมีขนาดใหญ่เกินไป กรุณาลองใช้รูปภาพอื่น',
      'vi':    'Ảnh quá lớn. Vui lòng thử ảnh khác.',
    })
  })

  // 写真の翻訳の日本語の文言は、文末に句点（。）を付けない（PR #39 の WW1）
  it('has no Japanese period at the end of the photo translation messages', () => {
    const keys: MessageKey[] = ['no_text_found', 'photo_too_much_text', 'photo_load_failed', 'photo_too_large']
    for (const key of keys) expect(MESSAGES[key].ja.endsWith('。'), key).toBe(false)
  })

  // 2つの文からなる日本語の文言は、句点も読点も使わず、文と文の間を改行にする（PR #39 の WW1 の続き）
  it('puts the two sentences of the Japanese photo translation messages on separate lines', () => {
    expect(getLocalizedMessage('photo_too_much_text', 'ja')).toBe('写真の文字が多すぎます\n訳したいところを撮り直してください')
    expect(getLocalizedMessage('photo_load_failed', 'ja')).toBe('写真を開けませんでした\n別の写真でお試しください')
    expect(getLocalizedMessage('photo_too_large', 'ja')).toBe('写真が大きすぎます\n別の写真でお試しください')
    for (const key of ['photo_too_much_text', 'photo_load_failed', 'photo_too_large'] as MessageKey[]) {
      const lines = MESSAGES[key].ja.split('\n')
      expect(lines, key).toHaveLength(2)
      for (const line of lines) expect(line, key).not.toMatch(/[。、]$/)
    }
    // 選んだ2つの言語で出すときも、日本語の中の改行はそのまま残り、言語の間は空行になる
    expect(getLocalizedMessage('photo_too_large', 'ja', 'en')).toBe('写真が大きすぎます\n別の写真でお試しください\n\nThe photo is too large. Please try another photo.')
  })

  // 写真のほかの、2つの文からなる日本語の文言も、句点も読点も使わず、文と文の間を改行にする（GOTALK-20）
  it('puts the two sentences of the Japanese messages on separate lines', () => {
    const expected: [MessageKey, string][] = [
      ['input_too_large',        '入力が長すぎます\n短くしてもう一度お試しください'],
      ['upstream_busy',          '混み合っています\nしばらくしてからお試しください'],
      ['daily_limit_reached',    '本日の利用上限に達しました\n明日またお試しください'],
      ['monthly_limit_reached',  '今月の利用上限に達しました\n来月またお試しください'],
      ['timeout',                '処理に時間がかかっています\nもう一度お試しください'],
      ['tts_too_long',           'この翻訳は長すぎます\n読み上げは500文字までです'],
      ['recording_too_long',     '録音が長すぎます\n短く区切って話してください'],
      ['microphone_denied',      'マイクへのアクセスが許可されていません\nアドレスの左のマークかスマホの設定でマイクを許可してください'],
      ['generic_error',          'エラーが発生しました\nもう一度お試しください'],
      ['language_unclear',       '言語を聞き取れませんでした\nもう一度お話しください'],
      ['request_timeout',        'うまく翻訳できませんでした\nもう一度お願いします'],
      ['recording_start_failed', 'うまく録音を始められませんでした\nもう一度お願いします'],
      ['recording_failed',       'うまく録音できませんでした\nもう一度お願いします'],
      ['microphone_no_audio',    'マイクの音を受け取れませんでした\nブラウザを一度終了してから開き直してください'],
    ]
    for (const [key, message] of expected) {
      expect(getLocalizedMessage(key, 'ja'), key).toBe(message)
      const lines = MESSAGES[key].ja.split('\n')
      expect(lines, key).toHaveLength(2)
      for (const line of lines) expect(line, key).not.toMatch(/[。、]$/)
    }
  })

  // 日本語の文言は、句点（。）も読点（、）も使わない（GOTALK-20）
  it('has no Japanese period or comma in any message', () => {
    for (const key of Object.keys(MESSAGES) as MessageKey[]) {
      expect(MESSAGES[key].ja, key).not.toMatch(/[。、]/)
    }
  })

  it('has messages in all 7 languages for all 17 keys', () => {
    const keys: MessageKey[] = [
      'input_too_large', 'service_unavailable', 'upstream_busy', 'daily_limit_reached', 'monthly_limit_reached', 'timeout', 'tts_too_long',
      'recording_too_long', 'microphone_denied', 'generic_error', 'language_unclear', 'request_timeout',
      'recording_start_failed', 'recording_failed', 'microphone_no_audio',
      'no_text_found', 'photo_too_much_text', 'photo_load_failed', 'photo_too_large',
    ]
    expect(Object.keys(MESSAGES).sort()).toEqual([...keys].sort())
    const languageIds = LANGUAGES.map(l => l.id)
    expect(languageIds).toEqual(['ja', 'en', 'zh-CN', 'zh-TW', 'ko', 'th', 'vi'])
    for (const key of keys) {
      expect(Object.keys(MESSAGES[key]).sort(), key).toEqual([...languageIds].sort())
      for (const id of languageIds) expect(MESSAGES[key][id].trim(), `${key} ${id}`).not.toBe('')
    }
  })
})
