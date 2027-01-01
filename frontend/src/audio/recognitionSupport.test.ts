import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { isIOS, shouldUseRecognition } from './recognitionSupport'
import { AUDIO_GLOBALS, IPHONE_UA, saveGlobals, setupSpeechRecognition, setupUserAgent } from '../test/audioMocks'

const CHROME_IOS = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/142.0.0.0 Mobile/15E148 Safari/604.1'
const MAC = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15'
const ANDROID = 'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Mobile Safari/537.36'

let restoreGlobals: () => void
beforeEach(() => { restoreGlobals = saveGlobals(AUDIO_GLOBALS) })
afterEach(() => restoreGlobals())

describe('recognitionSupport', () => {
  it.each([
    ['iPhone Safari', IPHONE_UA, 5, true],
    ['iPhone Chrome', CHROME_IOS, 5, true],
    ['iPad Safari (the same user agent as Mac)', MAC, 5, true],
    ['Mac', MAC, 0, false],
    ['Android Chrome', ANDROID, 5, false],
  ])('%s', (_, userAgent, touchPoints, ios) => {
    setupSpeechRecognition()
    setupUserAgent(userAgent, touchPoints)
    expect(isIOS()).toBe(ios)
    expect(shouldUseRecognition()).toBe(!ios)
  })

  it('is not used when the browser does not have it', () => {
    setupUserAgent(ANDROID, 5)
    expect(shouldUseRecognition()).toBe(false)
  })
})
