# UI

## 1. 利用者向けの文言の言語

画面で利用者に表示する案内、警告、エラーなどの文言は、原則として、今選ばれている2つの言語で表示します。

表示の順は言語を選んだ順とし、2つの文言の間には空行を入れます。

対応する文言がない言語は、英語で表示します。

HTTP の status、内部のエラーコード、OpenAI などの内部の情報は、利用者向けの文言として直接表示しません（必要な情報はログに残します）。

利用者向けの文言は、共通の関数を通して表示します。新しい文言を加えるときは、7言語（`ja`、`en`、`zh-CN`、`zh-TW`、`ko`、`th`、`vi`）の文言を用意します。

この決まりの対象は、画面に表示する文言です。画面に見えない `aria-label` と、`<html lang="ja">` は対象に入っていません（[5. 決まりの対象に入っていないもの](#5-決まりの対象に入っていないもの)）。

## 2. 共通の関数

共通の関数は `frontend/src/messages.ts` の `getLocalizedMessage(messageKey, language1, language2)` です。文言の辞書（`MESSAGES`）と、文言のキーの型（`MessageKey`）も同じファイルにあります。

- `messageKey` の文言を、`language1` と `language2`（言語の `id`）の順に取り、空行（`\n\n`）をはさんで連結します
- 辞書にその言語の文言がない場合は、英語の文言を使います
- 選んだ言語が1つだけの場合は、その言語の文言だけを返します。1つもない場合は、英語の文言を返します

通訳画面（`frontend/src/pages/InterpreterPage.tsx`）では、`showMessage(messageKey)` が、選んだ2つの言語（`selectedLanguages` の順）で `getLocalizedMessage` を呼び、エラーの表示の位置（`role="alert"`）に表示します。

API のエラーは、日本語の文字列ではなく `ApiError`（`frontend/src/api.ts`）の `messageKey` で扱い、表示の直前に文言にします。デバッグのため、`console.warn` にエンドポイント、status、エラーの種類（Backend の `code`、`frontend_timeout`、`TypeError` などのエラーの名前）を残します。発話の内容、翻訳の結果、音声のデータ、`e.message`、Backend の `error` の文字列はログにも残しません。

ログのエラーの種類（`reason`）に入れる応答の `code` は、Backend のログ（`backend/logsafe.go`）と同じく、`^[a-z0-9_]{1,64}$` に一致する場合だけそのまま残し、一致しない場合（大文字、空白、日本語を含む、65 文字以上、空文字など）は `invalid` にします。Backend 以外（nginx の設定の誤りや別の proxy）が JSON の `code` を返した場合に、その文字列がそのままログに出ないようにするためです。表示の判定（`messageKeyForCode` の許可リスト）は、絞る前の `code` で行います。

## 3. 文言のキーと出る場面

| キー | 文言（日本語） | 出る場面 |
| --- | --- | --- |
| `input_too_large` | 入力が長すぎます<br>短くしてもう一度お試しください | Backend の `input_too_large`（`/api/interpret` の 400、`/api/translate` の 400 と 413）。`/api/interpret` の 413 と `/api/tts` の場合を除く |
| `service_unavailable` | 現在サービスを利用できません | Backend の `service_unavailable`（503） |
| `upstream_busy` | 混み合っています<br>しばらくしてからお試しください | Backend の `upstream_busy`、`busy`（503）と `rate_limited`（429） |
| `daily_limit_reached` | 本日の利用上限に達しました<br>明日またお試しください | Backend の `daily_limit_reached`（429）。日本時間の0時に戻る |
| `monthly_limit_reached` | 今月の利用上限に達しました<br>来月またお試しください | Backend の `monthly_limit_reached`（429）。UTC の月の変わり目（日本時間の1日 9:00）に戻る |
| `timeout` | 処理に時間がかかっています<br>もう一度お試しください | Backend の `timeout`（504） |
| `tts_too_long` | この翻訳は長すぎます<br>読み上げは500文字までです | 読み上げる翻訳が 500 文字を超える場合（Frontend の確認）と、`/api/tts` の `input_too_large`。500 は `TTS_MAX_CHARS` から作ります |
| `recording_too_long` | 録音が長すぎます<br>短く区切って話してください | `/api/interpret` の 413（本文の形式によらない）。録音は 60 秒で自動で止まるので、ふつうは出ない |
| `microphone_denied` | マイクへのアクセスが許可されていません | `getUserMedia` が失敗した場合（エラーの `name` によらない。`NotAllowedError`、`SecurityError`、`NotFoundError`、`NotReadableError` など） |
| `recording_start_failed` | うまく録音を始められませんでした<br>もう一度お願いします | 録音の成立の**前**の失敗：`getUserMedia` の成功の後、録音の成立までに失敗した場合（audio track がない、track が `live` でない、`MediaRecorder` の作成や `start()` の例外）。録音の成立の後の失敗には使いません |
| `recording_failed` | うまく録音できませんでした<br>もう一度お願いします | 録音の成立の**後**の失敗：録音の途中の `MediaRecorder` の `onerror`、利用者の停止で `MediaRecorder` の `stop()` が例外を出した場合、`onstop` が見張りの時間（`RECORDER_STOP_TIMEOUT_MS`、今は 10 秒）以内に届かなかった場合、利用者の停止の前に `MediaRecorder` が自分で止まった場合（マイクの track が終わったときなど）。音声認識の文字がなく、録音のデータが 1024 バイト未満で、録音の長さが 1 秒未満の場合（押してすぐ止めた）。どの場合も録音は Backend に送りません（[speech-flow.md](speech-flow.md) の「10. エラー処理」） |
| `microphone_no_audio` | マイクの音を受け取れませんでした<br>ブラウザを一度終了してから開き直してください | 音声認識の文字がなく、録音のデータが 1024 バイト（`MIN_INTERPRET_AUDIO_BYTES`）未満で、録音の長さが 1 秒以上の場合（マイクの音が来ていない）。録音は Backend に送りません。1 秒未満のとき（押してすぐ止めた）は `recording_failed` を出します（[speech-flow.md](speech-flow.md) の「8.1 マイクの音が来ないときの検出」） |
| `generic_error` | エラーが発生しました<br>もう一度お試しください | 対応する文言がない status や `code`（502 `upstream_error` など）、ネットワークのエラー（`fetch` の reject）、応答が JSON として読めない場合など |
| `language_unclear` | 言語を聞き取れませんでした<br>もう一度お話しください | `/api/interpret` と `/api/translate`（再翻訳）の 422 `language_mismatch` |
| `request_timeout` | うまく翻訳できませんでした<br>もう一度お願いします | Frontend の `fetch` の timeout（`AbortController` の abort。`/api/interpret` と `/api/photo` は 65 秒、再翻訳の `/api/translate` は 30 秒）。Backend の 504（`timeout`）とは別の文言です |
| `no_text_found` | 写真から文字を読み取れませんでした | `/api/photo` の 422 `no_text_found`（写真に文字が見つからない） |
| `photo_too_much_text` | 写真の文字が多すぎます<br>訳したいところを撮り直してください | `/api/photo` の 422 `photo_too_much_text`（訳の出力が上限で切れた） |
| `photo_load_failed` | 写真を開けませんでした<br>別の写真でお試しください | 写真の前処理の失敗（`createImageBitmap()`、canvas、`toBlob()` の失敗と、`toBlob()` が `null` を返した場合）。`/api/photo` の問い合わせの失敗には使いません |
| `photo_too_large` | 写真が大きすぎます<br>別の写真でお試しください | 縮めた写真が品質 0.6 でも 1,032,192 バイト（`MAX_UPLOAD_BYTES`）を超える場合（送りません）と、`/api/photo` の 413（本文の形式によらない） |

7言語の文言は `frontend/src/messages.ts` の `MESSAGES` を参照してください。

エラーの文言は国旗の欄のすぐ下、スクロールする部分の外に表示します。履歴や長い訳があっても、下へスクロールしていても見えます。

表の `<br>` は改行です。日本語の文言のうち2つの文からなるもの（`input_too_large`、`upstream_busy`、`daily_limit_reached`、`monthly_limit_reached`、`timeout`、`tts_too_long`、`recording_too_long`、`recording_start_failed`、`recording_failed`、`microphone_no_audio`、`generic_error`、`language_unclear`、`request_timeout` と、写真の翻訳の `photo_too_much_text`、`photo_load_failed`、`photo_too_large`）は、句点も読点も使わず、文と文の間を改行（`\n`）にしています。エラーの表示の位置（`error-text`）は `white-space: pre-line` なので、この改行と、2つの言語の間の空行は、そのまま表示されます。

読み上げ（`/api/tts`）のエラーは、`tts_too_long`、`service_unavailable`、`upstream_busy`、`daily_limit_reached`、`monthly_limit_reached`、`timeout` の場合だけ表示します。表示する文言がないエラー（502、ネットワークのエラー、timeout など）では何も表示せず、ログにだけ残します。本番の通訳の画面（`InterpreterPage`）では、録音中のリアルタイム翻訳はしません。

## 4. まだ共通の関数に寄せていない文言

次の既存の案内の文言は、`frontend/src/pages/InterpreterPage.tsx` の中に言語ごとの辞書を持ち、それぞれの書き方で表示しています。今後、順次、共通の関数に寄せます。

- 「ただいま翻訳中です」（`TRANSLATING_MESSAGES`）、「しばらくお待ちください」（`PLEASE_WAIT_MESSAGES`）：処理中の表示。話した人の言語、相手の言語の順に、改行1つで並べます
- 「国旗をタップして話してください」（`FLAG_TAP_MESSAGES`）：それぞれの国旗の上と下に、その国旗の言語で表示します
- 録音中の画面の案内の文言「話し終わったら画面をタップしてください」（`RECORDING_GUIDE_MESSAGES`）：押した国旗の言語の1言語だけで表示します（[録音中の画面](#6-録音中の画面)）
- 逆翻訳の見出し（`BACK_TRANSLATION_LABELS`）：選んだ2つの言語を ` / ` で並べます

## 5. 決まりの対象に入っていないもの

画面に見えない `aria-label` と、`frontend/index.html` の `<html lang="ja">` は、今は日本語だけで（録音中の画面の `aria-label` を除きます。録音中の画面と下のボタンの `aria-label` は、押した国旗の言語です。[録音中の画面](#6-録音中の画面)）、[1. 利用者向けの文言の言語](#1-利用者向けの文言の言語) の決まりの対象に入っていません。4. の文言（画面に表示する文言で、今後共通の関数に寄せるもの）とは別の扱いです。

スクリーンリーダーの利用者への対応として、これらを2つの言語にするか、どの言語にするか（2つの言語を続けて読み上げるとどう聞こえるか、など）を、今後別に検討します。

| 箇所 | 今の値 | 対象の要素 |
| --- | --- | --- |
| `frontend/src/pages/LanguageSelectPage.tsx` | `使用する言語を2つ選択` | 言語の選択の画面の、言語のカードの一覧 |
| `frontend/src/pages/InterpreterPage.tsx` | `トップ画面へ戻る` | 通訳の画面の「GoTalk」の見出し（タップで戻る） |
| `frontend/src/pages/InterpreterPage.tsx` | `${lang.label}で話す`、`${lang.label}の録音を停止` | 国旗のボタン |
| `frontend/src/pages/InterpreterPage.tsx` | `原文を編集` | 原文の編集の textarea |
| `frontend/src/pages/InterpreterPage.tsx` | `入力`（原文が空のとき）、`編集`（原文があるとき） | 原文の入力と編集のボタン（[原文の入力と編集](#7-原文の入力と編集)） |
| `frontend/src/pages/InterpreterPage.tsx` | `発声する` | 読み上げのボタン |
| `frontend/src/pages/InterpreterPage.tsx` | `〇行目を発声する` | 写真の1行だけを読み上げるボタン |
| `frontend/src/pages/InterpreterPage.tsx` | `写真から翻訳` | カメラのボタン（[写真の翻訳](#8-写真の翻訳)） |
| `frontend/index.html` | `<html lang="ja">` | ページの言語（スクリーンリーダーの読み上げの言語の判定に使われます） |

開発用の確認のページ（URL の末尾に `#tts-test` を付けたときの `frontend/src/pages/TtsTestPage.tsx`）は、開発者が実機で動作を確かめるためのもので、通常の画面からはリンクしていません。このページの文言は日本語だけで、[1. 利用者向けの文言の言語](#1-利用者向けの文言の言語) の決まりの対象外です。URL の query に `diag` を付けたときに通訳の画面の下に出す診断の表示（「更新」「コピー」。[testing.md](testing.md) の「診断の表示（?diag）」）も開発用で、文言は日本語だけで、この決まりの対象外です。

## 6. 録音中の画面

国旗をタップしてから録音を止めるまで（状態が `starting` か `recording` で、録音中の国旗があるとき）、画面全体を録音中の画面（オーバーレイ、`recording-overlay`）で覆います。`stopping` になった時点で消えます（その後の `processing` では、今までどおり翻訳のカードに「ただいま翻訳中です」を出します）。キャンセル、中断（裏に回す、`pagehide`、戻る）、録音の失敗、マイクの音が来ないときの検出では、状態が `idle` になるので消えます。

- 画面全体を覆う要素（`position: fixed; inset: 0;`）で、背景は半透明のグレー（`rgba(40, 40, 48, 0.72)`）です。下の画面（国旗、カードなど）が透けて見えます。`z-index` は、題名、国旗、診断の表示（`?diag`）を含む画面のすべての要素より上です
- 上から順に、次を並べます
  1. 案内の文言（`RECORDING_GUIDE_MESSAGES`）：押した国旗の言語の1言語だけを白の文字で出します（[1. 利用者向けの文言の言語](#1-利用者向けの文言の言語) の2つの言語の表示とは違います。話している本人に向けた案内のためです）。表にない言語のときは英語です

     | 言語 | 文言 |
     | --- | --- |
     | `ja` | 話し終わったら画面をタップしてください |
     | `en` | When you finish speaking, tap the screen. |
     | `zh-CN` | 说完后请点击屏幕。 |
     | `zh-TW` | 說完後請點擊螢幕。 |
     | `ko` | 말씀이 끝나면 화면을 탭해 주세요. |
     | `th` | เมื่อพูดจบแล้ว กรุณาแตะหน้าจอ |
     | `vi` | Khi nói xong, vui lòng chạm vào màn hình. |

  2. 文字の領域：話した文字（`recognizedText`）を大きめの白の文字で出します。訳は出しません（録音中に `/api/translate` は呼びません）。領域の高さには上限を付け（`flex: 1`、`min-height: 0`、`overflow-y: auto`）、長くなったらこの領域だけが縦にスクロールします。話した文字が届くたびに、末尾（最新の行）までスクロールします。利用者が自分でスクロールして戻している場合も、新しい文字が届けば末尾に戻します（話している本人が最新の文字を見ることを優先します）。`aria-live="polite"` です
  3. 棒グラフ（[6.1](#61-棒グラフ)）
  4. 下のボタン：画面の下の中央（親指の届く位置）の、直径 72px の円です。下の余白は `calc(24px + env(safe-area-inset-bottom))` です。`recording` のときは白の四角（■、停止）、`starting` のときは白の ×（キャンセル）です。`aria-label` は、押した国旗の言語の「停止」（`STOP_BUTTON_LABELS`）か「キャンセル」（`CANCEL_BUTTON_LABELS`）です

     | 言語 | 停止 | キャンセル |
     | --- | --- | --- |
     | `ja` | 停止 | キャンセル |
     | `en` | Stop | Cancel |
     | `zh-CN` | 停止 | 取消 |
     | `zh-TW` | 停止 | 取消 |
     | `ko` | 정지 | 취소 |
     | `th` | หยุด | ยกเลิก |
     | `vi` | Dừng | Hủy |

- タップの扱い
  - `recording` のとき：録音中の画面のどこをタップしても（下のボタン、案内の文言、文字の領域、透けて見える国旗や題名の上を含む）、録音を止めます（今までの、同じ国旗の2回目のタップと同じ `stopRecording()`）。`stopRecording()` は `recording` のときだけ止めるので、2回目以降のタップは何もしません
  - `starting` のとき：録音中の画面の本体のタップは何もしません（マイクの許可のダイアログの操作の間の誤タップで、取り消さないためです）。下のボタン（×）だけが、取り消し（`abort('cancel')` で録音のセッションを片付けて `idle` に戻す。文言は出さない。[speech-flow.md](speech-flow.md) の「5. 音声入力状態」）をします
- 録音中は、録音中の画面のほかに動くものを出しません。国旗の波紋、国旗の下の横に流れる文字、入力中の翻訳のカード（`live-translation-card`）は出しません。録音中の国旗は、赤い縁取り（`lang-flags-bar__btn--recording-static`）だけで、赤い影の脈打ちはしません
- 下の要素を操作できないようにする：録音中の画面と、下の click shield を出している間は、題名の `header`、国旗の帯（`lang-flags-bar`）、本文（`page-content`）、診断の表示（`?diag` のときの `diagnostics-panel-wrap`）に `inert` を付けます（キーボードやスクリーンリーダーでも操作できません）。録音中の画面は `role="dialog"`、`aria-modal="true"` で、`aria-label` は案内の文言と同じ文字です。録音中の画面が出たら、下のボタンにフォーカスを移します（`preventScroll`）

### 6.1 棒グラフ

5本の縦の棒で、高さを上下させます（棒ごとに少しずつずらします）。

- 棒グラフは、**音声認識の途中の文字が更新されている間だけ動きます**。声そのものを検知しているのではないので、話していても認識の文字が更新されなければ止まります（音声認識が遅れたとき、聞き取れなかったときなど）
- 音声認識を使わないとき（iPhone と iPad、音声認識のないブラウザ）は、途中の文字が来ないので、声の大きさ（`onLevel`）が `VOICE_LEVEL_MIN` 以上の間だけ動かします。録音中の画面の文字は、案内の文言のままです
- 録音中（`recording`）のときだけ動きます。停止の後（`stopping`）に遅れて届いた音声認識の文字では動きません（その文字も、送信と表示には今までどおり使います）
- 音声認識の途中の文字が前と違うときだけ、動いている状態にし、800ms のタイマーを掛け直します。800ms の間に違う文字が届かなければ止めます。同じ文字がもう一度届いても延長しません（送信用の `recognizedTextRef` とは別に、棒グラフ用に最後の文字を持ちます）
- 止まっているときは、棒を低い一定の高さに戻し、色を薄くします
- 録音の開始、停止、キャンセル、中断、録音の失敗（`onStartFailed`、`onRecorderError`）、最後のデータがそろったとき（`onRecordingStopped`）、画面が外れるときに、タイマーを消して止めます
- 動きを減らす設定（`prefers-reduced-motion: reduce`）のときは、棒を動かさず、動いているときに棒の色を濃くするだけにします

### 6.2 タップの通り抜けの守り（click shield）

iPhone では、タップで要素が消えた直後に、同じ位置の下の要素に遅れて click が届くことがあります（ghost click）。録音を止めた後は、すぐに `idle` に戻る経路（マイクの音が来ないときなど）もあるので、下の国旗で次の録音が始まるおそれがあります。

そのため、録音中の画面が消えた時点から 400ms の間、透明な盾（`recording-click-shield`）を画面全体に出します。

- 理由を問わず（停止、キャンセル、中断、録音の失敗、マイクの音が来ないときの検出）、録音中の画面が消えたときに出します。録音中の画面が消える描画と盾が出る描画の間を空けないよう、変化は `useLayoutEffect` で見ます
- 盾は、録音中の画面と同じ `position: fixed; inset: 0;` で、背景は透明、`z-index` は録音中の画面と同じです。`onClick` で `preventDefault()` と `stopPropagation()` をして、何もしません（`onPointerDown` では受けません。`pointerdown` で消すと、その後の click が下に届く余地を増やすためです）
- 盾を出している間も、下の要素の `inert` を続けます。盾のタイマーは、画面が外れるときに消します

## 7. 原文の入力と編集

原文のカード（`source-card`）の右の鉛筆のボタンで、話さなくても文字を打って翻訳できます（GOTALK-6）。話した文の手直しにも使います。

- 押せるとき：状態が `idle`、`ready`、`speaking` のとき（原文が空でも押せます）。録音中、翻訳中（`starting`、`recording`、`stopping`、`processing`）と、編集の間は押せず、薄く表示します（`opacity: 0.3`）
- `aria-label`：原文が空なら「入力」、あれば「編集」です（日本語だけ。[5. 決まりの対象に入っていないもの](#5-決まりの対象に入っていないもの)）
- 押したとき：原文があればその文字を入れた状態で、空なら空の状態で、原文のカードが文字を打つ欄（`textarea`）になります。新しい文を打つときは、利用者が消して打ちます（「新しい入力」と「手直し」を分けるボタンはありません）。iPhone では、タップの処理の中で `focus()` を呼ばないとキーボードが出ないことがあるため、ボタンのタップの処理の中で、`flushSync` で `textarea` を描画してから、同じ処理の中でフォーカスを移し、カーソルを末尾に置き、高さを合わせます
- 大きさと位置：押せる範囲は 44px 角（中の鉛筆のアイコンは 24px）で、原文のカードの縦の中心に置きます（`top: 50%; transform: translateY(-50%);`、右から 8px）。原文が空のときも1行分の高さ（原文の 24px × 1.45 = 34.8px。`min-height`）を保つので、空のときと1行のときでカードの高さは変わりません。原文の左右の余白（`padding: 20px 56px`）は、左のカメラのボタン（[8. 写真の翻訳](#8-写真の翻訳)）と右の鉛筆のボタンが、原文の文字と `textarea` に重ならない幅です
- 確定：次のどれでも確定します。前後の空白を除いた文字が空なら何もしません。前の原文と同じ文字で、その翻訳が出ているときも何もしません。同じ文字でも、翻訳が出ていなければ（訳し直しの失敗、中断、`language_unclear` の後など）訳し直します。それ以外は、`/api/translate` に選んだ2つの言語を送り、どちらの言語かを判定して訳します（今までの編集の後の再翻訳と同じ。どちらでもなければ `language_unclear`）。翻訳中の表示（「ただいま翻訳中です」）の言語の順は、最後に押した国旗から決めます（打った文の言語は応答が来るまで分からないため）。翻訳の結果は翻訳のカードに出し、履歴に足します。訳し直しを始めるとき（`/api/translate` を呼ぶ直前）に、前の翻訳、逆翻訳、読み上げの文を消します（読み上げのボタンも消えます）。新しい原文と前の原文の翻訳が、一組のように並ばないようにするためです。訳し直しが失敗したとき（通信のエラー、時間切れ、混み合いなど）や、ページを離れて中断したときも、前の翻訳は戻さず、`idle` になります。打った文は原文のカードに残すので、もう一度確定すれば訳し直せます
  - 画面の、`textarea` の外をタップする：編集の間だけ、画面の一番上の要素（`interpreter-page`）に `interpreter-page--editing` を付け、タップを capture の段階で、下の要素より先に受けます。`preventDefault()` と `stopPropagation()` をしてから確定します（`confirmEditFromTap()`。`textarea` にフォーカスがあれば `blur()` して `blur` の処理で確定し、フォーカスがなければ（iPhone が `focus()` を受け付けなかった、裏に回して戻った、など。フォーカスのない要素の `blur()` は `blur` の出来事を出さないため）直接確定します）。**このタップでは、確定のほかに何も起こしません**（国旗の録音、題名の戻る、読み上げ、写真を選ぶ画面などは起きません。もう一度タップすれば、ふつうに動きます）。`mousedown` の既定の動き（フォーカスの移動）も止めます（click の前に `blur` で確定して、click が下の要素に届かないようにするためです）
    - iPhone の Safari では、押せない要素（ただの文字や余白）をタップしても click が出ないことがあるため、編集の間だけ `cursor: pointer` にします。ボタンは `pointer-events: none` でタップの対象から外し、下の要素に届けます（`disabled` の `<button>` の上のタップは、親へのイベントの伝わり方に頼れないためです）
    - **透明な覆いを画面全体に出す形（`position: fixed` と `z-index`）には戻しません。** 2027-01-01 に iPhone の Safari で見比べたところ、覆いがあると、`textarea` の文字を長押ししてもカーソルを動かせず、覆いをなくすと動かせました。`textarea` の `overflow` を `auto` にした形でも動かせなかったので、`hidden` のままにします
  - `blur`：iPhone のキーボードの「完了」など
  - Enter（Shift なし）：ただし、日本語の入力の変換を確定する Enter（`isComposing` が真か、`keyCode` が 229）では確定しません
- 取り消し：Escape で、訳さずに元の原文に戻します
- `textarea` の中のタップでは確定しません
- 中断のとき（[speech-flow.md](speech-flow.md) の 6.6）

  | 理由 | 編集の扱い |
  | --- | --- |
  | `hidden`（裏に回す、別のアプリに切り替える） | 編集を続けます（閉じず、確定もしません）。打っている途中に、別のアプリで調べて戻ってくる使い方があるためです。戻ったら、`textarea` をタップすれば打ち続けられ、ほかの場所をタップすれば確定します（フォーカスがなくても確定します） |
  | `pagehide`（ページを離れる。bfcache を含む） | 訳さずに取り消して閉じます（ページを離れるときに問い合わせを始めないためです） |
  | `back`、`unmount` | 訳さずに取り消して閉じます |
  | `pageshow`（bfcache から戻る） | 編集の状態が残っていれば、訳さずに取り消して閉じます（`pagehide` で閉じているはずですが、残っていた場合の守りです） |

  ただし、ブラウザが裏に回すときなどに `textarea` の `blur` を出した場合は、その `blur` で確定します（`blur` の扱いは変えていません）

## 8. 写真の翻訳

原文のカードの左のカメラのボタンで、メニュー、看板、案内板などの写真の文字を読み取って訳せます（GOTALK-7）。**選んだ写真は、翻訳のために OpenAI に送ります。サーバーには残しません**（Backend はディスクに書かず、メモリの中だけで扱います。[api.md](api.md) の「8. POST /api/photo」）。

- 大きさと位置：鉛筆のボタンと同じ大きさと見た目（押せる範囲は 44px 角、中のカメラのアイコンは 24px）で、原文のカードの左端の縦の中心に置きます（`top: 50%; transform: translateY(-50%);`、左から 8px。`source-card__camera`）。`aria-label` は「写真から翻訳」です（日本語だけ。[5. 決まりの対象に入っていないもの](#5-決まりの対象に入っていないもの)）
- 押せるとき：状態が `idle` か `ready` で、原文の入力と編集の間でないときだけです。それ以外（録音中、翻訳中、読み上げ中、編集の間）は押せず、薄く表示します（`opacity: 0.3`）
- 編集の間：鉛筆のボタンと同じく `source-card__camera--editing`（`pointer-events: none`）を付け、その位置のタップを原文のカードに届けて、編集を確定します（写真を選ぶ画面は開きません）
- 押したとき：画面に置いた見えない `<input type="file" accept="image/*">`（`photo-input`）の `click()` を、タップの処理の中で呼び、iPhone の標準の選ぶ画面（「写真を撮る」「写真ライブラリ」「ファイルを選択」）を出します。すぐカメラを開かないよう、`capture` 属性は付けません。選ぶ画面で取り消したときは、何もしません（`change` が来ません）。写真が選ばれたら、ファイルを取り出した後に `input` を空に戻します（同じ写真をもう一度選べるように）
- 写真が選ばれたら、最初の `await` より前に、前の原文、翻訳、逆翻訳、読み上げの文、写真の行、エラーの文言を消し、`processing` にします（国旗、鉛筆、カメラ、読み上げのボタンは押せなくなります。翻訳中の表示は、左の国旗、右の国旗の言語の順です）
- 前処理：`createImageBitmap(file, { imageOrientation: 'from-image' })` で開き（HEIC も iPhone のブラウザが開きます。写真の向きの情報に従います）、長辺を 1280px 以下に縮めて（小さい写真は拡大しません）、`canvas` から品質 0.8 の JPEG にします。1,032,192 バイト（`MAX_UPLOAD_BYTES`）を超えたら、品質 0.6 で1回だけ作り直し、それでも超えたら送らずに `photo_too_large` を出して `idle` に戻ります。`ImageBitmap.close()` と、`canvas` の幅と高さを 0 に戻す片付けは、成功でも失敗でも行います。開けない、縮められないときは `photo_load_failed` です
- 問い合わせ：`/api/photo` に `image`（`photo.jpg`）と `languages`（選んだ2言語。`selectedLanguages` の順）を送ります。65 秒のタイマーは送る直前から始めます。問い合わせの失敗の文言は、ほかの API と同じく `code` で決め（`no_text_found`、`photo_too_much_text` など）、ネットワークのエラーは `generic_error`、時間切れは `request_timeout` です（`photo_load_failed` にはしません）。413 は `photo_too_large` です
- 中断：前処理と問い合わせは、`/api/interpret` と同じ1つの問い合わせの番号で扱います。`pagehide`、戻る、外れるで止め（前処理の途中なら `/api/photo` に送りません）、止めた後の失敗は画面に出しません。裏に回すだけ（`hidden`）では止めません
- 結果の表示：原文のカードに読み取った文字（全部の行を改行でつないだもの）を入れ（見せるのは2行まで。全部の行は翻訳のカードに並び、編集を始めると全部見えます）、翻訳のカードに、行ごとに「元の行（15px、薄い色）」と「訳の行（今の翻訳の文字と同じ 22px）」を1組ずつ縦に並べます（`photo-lines`）。逆翻訳の欄（見出しを含む）は出しません。行が2つ以上あるときは、行ごとに、その行の訳だけを読む小さいボタン（44px 角、`photo-lines__speak`。`aria-label` は「〇行目を発声する」）を右端に出し、読んでいる行のボタンを緑にします。訳を全部まとめて読む大きいボタンは、一覧の上の右端に置きます。まとめた訳が 500 文字を超えるときは読めないので、大きいボタンは出しません。行が1つだけのときは、今までどおり大きいボタンだけです。読み上げの音声の取り置きは、最後に読んだ1つだけです。履歴には、全部の行の原文と訳を1件にして足します。日付と時刻の表示の言語は、一番多い原文の言語が選んだ2言語のどちらでもない（`other`）ときは、一番多い訳の言語です
- 写真の行を消すとき：国旗のタップ（録音の開始）、原文の編集の確定（`/api/translate` で訳し直すとき）、次の写真の前処理の開始。原文の編集で訳し直した後は、ふつうの翻訳の表示（逆翻訳あり）になります。原文が 500 文字を超えていれば、今までどおり `/api/translate` の `input_too_large` の文言になります

## 9. ロゴ

ロゴは「重なる2つの吹き出し」です（GOTALK-5）。2人の言葉が重なって通じることを表します。色は `--color-primary`（`#2563eb`）、`#60a5fa`、重なりの `#1e3a8a` の3色です。

| 場所 | ファイル |
| --- | --- |
| 言語を選ぶ画面と通訳の画面の見出し | `frontend/src/Logo.tsx`（SVG。左の吹き出しと文字の色は CSS の `color` に合わせます） |
| ブラウザのタブ | `frontend/public/favicon.svg` と、SVG のアイコンに対応しないブラウザ用の `frontend/public/favicon-32.png`。小さくても形がつぶれないよう、青い地に置き、重なりをすき間に替えた形です |
| iPhone の「ホーム画面に追加」 | `frontend/public/apple-touch-icon.png`（180×180。角は iPhone が丸めるので、四角のまま） |

文字の部分は Figtree（SIL Open Font License 1.1）を輪郭にしたもので、フォントのファイルは読み込みません。

## 10. 関連ドキュメント

- [api.md](api.md)
- [speech-flow.md](speech-flow.md)
- [translation-flow.md](translation-flow.md)
- [testing.md](testing.md)
