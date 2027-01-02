# Architecture

## 1. システム概要

GoTalk は、異なる言語を話す 2 人がブラウザ上で会話するための音声通訳 Web アプリケーションです。

現在の GoTalk は、国旗ボタンで開始した発話を `MediaRecorder` で録音し、録音終了時に音声を Backend の `/api/interpret` に送って確定翻訳とバックトランスレーションを取得します（認識テキストがなく、録音のデータがほとんどないときは送りません）。マイクはページ全体で1つ持ち、録音のたびに開き直しません。録音と並行してブラウザの `SpeechRecognition` も動かし、認識テキストが得られた場合はそのテキストを `transcript` として同じリクエストに添えます。Backend は `transcript` があればそれを翻訳し、なければ OpenAI の音声文字起こし API で言語判定と文字起こしを行ってから翻訳します。翻訳文は Frontend に表示され、必要に応じて `/api/tts` で音声合成して `AudioContext` で再生します。

録音中は `SpeechRecognition` の認識テキストを表示するだけで、訳はしません（本番の通訳の画面（`InterpreterPage`）では、録音中のリアルタイム翻訳はしません）。`/api/translate` は、文字の入力（原文が空の状態からの入力と、原文の編集）を確定したときの翻訳に使います。`/api/photo` は、カメラのボタンで選んだ写真の中の文字を読み取って、行ごとに訳します（写真の翻訳。写真は翻訳のために OpenAI に送り、サーバーには残しません）。

Frontend は React / TypeScript / Vite で実装され、言語選択、録音、`SpeechRecognition`、文字の入力と原文の編集、写真の選択と前処理（縮めて JPEG にする）、翻訳結果表示、バックトランスレーション表示、TTS 再生、会話履歴表示を担当します。Backend は Go の `net/http` で実装され、OpenAI API キーをサーバー側で扱い、文字起こし、翻訳、バックトランスレーション、固有名詞保護、写真の文字の読み取りと翻訳、TTS を実行します。

この文書は GoTalk のシステム設計の入口です。翻訳処理、音声処理、固有名詞保護、API 詳細は個別ドキュメントにまとめています。ここでは現在の実装に基づく全体像を整理します。

## 2. 全体構成

```mermaid
flowchart LR
  User[User Browser] --> Frontend[Frontend<br/>React / TypeScript / Vite]
  Frontend -->|MediaRecorder| Recorder[録音音声]
  Frontend -->|SpeechRecognition| BrowserSpeech[Web Speech API]

  BrowserSpeech -->|recognized text| Frontend
  Frontend -->|POST /api/interpret<br/>multipart audio + languages + speaker + optional transcript| Backend[Backend<br/>Go net/http]
  Frontend -->|POST /api/translate<br/>JSON text + languages| Backend
  Frontend -->|POST /api/tts<br/>JSON text| Backend
  Frontend -->|POST /api/photo<br/>multipart image + languages| Backend

  Backend -->|language detection / transcription| Transcriptions[OpenAI Audio Transcriptions API<br/>OPENAI_TRANSCRIBE_MODEL default gpt-transcribe]
  Backend -->|translation / back translation| Responses[OpenAI Responses API<br/>OPENAI_MODEL default gpt-6-luna]
  Backend -->|photo text reading and translation| Vision[OpenAI Responses API<br/>OPENAI_VISION_MODEL default gpt-6-luna]
  Backend -->|speech synthesis| TTS[OpenAI Realtime API<br/>OPENAI_TTS_MODEL default gpt-realtime-2.1-mini]

  subgraph Runtime[Docker Compose runtime]
    Frontend
    Backend
  end
```

主な実装単位:

| 領域 | 主なファイル | 役割 |
| --- | --- | --- |
| Frontend | `frontend/src/App.tsx` | 言語選択画面と通訳画面の切り替え |
| Frontend | `frontend/src/pages/LanguageSelectPage.tsx` | 2 言語の選択 |
| Frontend | `frontend/src/pages/InterpreterPage.tsx` | 画面の状態、写真の選択と前処理、翻訳 API 呼び出し、TTS 再生、履歴表示 |
| Frontend | `frontend/src/hooks/useKeptAudioSession.ts` | 録音のセッション（`MediaRecorder`、`SpeechRecognition`、音量の取得）と診断の記録 |
| Frontend | `frontend/src/audio/*.ts` | マイクの持ち方（`keptMic.ts`）、音声認識を使うかの判断（`recognitionSupport.ts`）、録音を WAV に直すこと（`wav.ts`）、音の扱いの宣言（`audioSessionType.ts`） |
| Frontend | `frontend/src/api.ts` | API の timeout、送る大きさと文字数の上限、エラーの扱い |
| Frontend | `frontend/src/messages.ts` | 利用者向けの文言（7言語） |
| Frontend | `frontend/src/languages.ts` | 対応言語と `SpeechRecognition` 用 locale |
| Backend | `backend/main.go` | API handler、翻訳の OpenAI API 呼び出し、全体の制御 |
| Backend | `backend/transcribe.go` | 文字起こしの呼び出しと、話した言語（翻訳の向き）の決定 |
| Backend | `backend/tts.go` | 読み上げ。提供元は `speechSynthesizer` の差し替えで変えられる（今は OpenAI Realtime API だけ） |
| Backend | `backend/cost.go` | OpenAI の呼び出し1回の最大の費用と、返ってきた使用量からの費用 |
| Backend | `backend/staging.go` | ステージングの合言葉と、期限付きの印の確かめ |
| Backend | `backend/ratelimit.go` | 回数の制限（全体の流量、同時の処理数、1日と1か月の枠、IP ごとの制限） |
| Backend | `backend/photo.go` | `/api/photo` の handler、画像と Structured Outputs の OpenAI 呼び出し（`callOpenAIVision`）、応答の確かめ |
| Backend | `backend/propnoun.go` | 固有名詞抽出、プレースホルダ保護、復元、検証、リトライ |
| Backend | `backend/nameorder.go`、`backend/japanesename.go`、`backend/spokenname.go` | 姓と名の順番の決まりと、日本人の名前の見分け（[proper-noun-protection.md](proper-noun-protection.md) の 11 章と 12 章） |
| Backend | `backend/wholetext.go` | 訳に文の一部が欠けたときの、1回だけのやり直し |
| Backend | `backend/wav.go` | 受け取る録音の形（WAV）の確かめ |
| Backend | `backend/languages.go`、`backend/langcodes.go` | 対応言語の表と、ログに出してよい言語コード |
| Backend | `backend/limits.go` | 入力の上限、処理の deadline、OpenAI の呼び出しの回数の上限 |
| Backend | `backend/logsafe.go` | 発話の内容を含まないログの部品 |
| Runtime | `docker-compose.yml` | frontend / backend / frontend-dev / backend-dev の Compose 定義 |
| Runtime | `docker-compose.staging.yml` | ステージングだけで使う override（`frontend`、`backend` の `mem_limit` と、合言葉の設定） |
| CI/CD | `.github/workflows/*.yml` | CI、CD、Codex review ラベル運用 |

## 3. Frontend の責務

Frontend はブラウザ上の会話 UI と、Backend API へのリクエスト生成を担当します。

- 2 つの利用言語を選択する
- 選択した言語ごとの国旗ボタンで録音を開始し、録音中の画面（グレーの画面）のタップ（■ のボタンを含む）で停止する。開始の途中（マイクの準備の間）は × のボタンで取り消せる
- マイクをページ全体で1つ持ち（録音のたびに開き、録音が終わったときと、画面を離れるときに閉じる）、その音声を `MediaRecorder` で録音する
- 録音と並行して `SpeechRecognition` / `webkitSpeechRecognition` を動かし、認識テキストを表示する（iPhone と iPad では使わず、録音を Backend で文字に起こす。[speech-flow.md](speech-flow.md) の 6.1）
- 録音終了時に音声を `/api/interpret` へ送り、確定翻訳とバックトランスレーションを取得する。タップされた国旗の言語を `myLanguage` と `speaker`、もう一方を `theirLanguage` として送り、認識テキストがあれば `transcript` として添える。認識テキストがなく、録音のデータが 1024 バイト未満のときは送らずに知らせる
- 原文、翻訳文、バックトランスレーションを表示する
- 文字の入力（原文が空の状態からの入力と、原文の編集）を確定したとき、`/api/translate` で翻訳する
- 原文のカードの左のカメラのボタンで写真を選び、長辺 1280px 以下の JPEG に縮めて `/api/photo` に送り、行ごとの「元の行／訳の行」を表示する（逆翻訳は出さない。[ui.md](ui.md) の「8. 写真の翻訳」）
- `/api/tts` から返る `audio/wav` を `AudioContext` で再生する（マイクを開いたまま `<audio>` で鳴らすと次の録音が壊れるため、`<audio>` は使わない）。マナーモードでも鳴るよう、再生の前に Audio Session API（`navigator.audioSession.type`）で音の扱いを `play-and-record` と宣言する（対応していないブラウザでは何もしない。`frontend/src/audio/audioSessionType.ts`）。デコード済みの音声を1組取っておき、同じ文字の2回目からは `/api/tts` を呼ばずに鳴らす
- 画面内に会話履歴を保持して表示する

Vite の開発サーバーでは `frontend/vite.config.ts` の proxy により、`/api` リクエストを `VITE_BACKEND_URL` または `http://localhost:8080` へ転送します。

## 4. Backend の責務

Backend は Go の単一 HTTP サーバーとして動作し、OpenAI API キーをサーバー側だけで扱います。

- API routing を提供する（CORS のヘッダは付けない。ブラウザから見て Frontend と API は同じオリジン）
- `/health` でヘルスチェックを返す
- `/api/interpret` で録音音声を受け取り、確定翻訳とバックトランスレーションを実行する
- `/api/translate` でテキスト翻訳とバックトランスレーションを実行する
- `/api/tts` で翻訳文の音声合成を実行する
- `/api/photo` で写真（JPEG）を受け取り、OpenAI Responses API を1回だけ呼んで、写真の中の文字の読み取りと行ごとの翻訳を実行する（写真はディスクに書かず、メモリの中だけで扱う）
- OpenAI Audio Transcriptions API、Responses API、Realtime API（読み上げ）を呼び出す
- 必要な場合に固有名詞保護を適用し、OpenAI への入力ではプレースホルダを保持させる
- `/api/interpret` では、`transcript` がある場合は `speaker` に一致する言語を翻訳元にする。`transcript` がない場合は1回の文字起こしで文字と言語を受け取り、その言語を選択言語と照合して翻訳元を決める（決められないときは `speaker` を使う）
- `/api/translate` では、固有名詞保護を適用する経路（保護経路）では入力文字種や名前表現と選択言語から翻訳方向を決め、固有名詞保護を使わない経路（保護なし経路）では OpenAI Responses API で 2 言語候補から翻訳元を判定する
- `language_mismatch`、`translation failed`、`tts failed` などのエラーを `{"error","code"}` の JSON で返す
- 入力の大きさ、OpenAI の出力（`max_output_tokens`）、1リクエストあたりの OpenAI の呼び出しの回数、全体の流量、同時の処理数、1日の利用量を制限する（[rate-limit-design.md](rate-limit-design.md)）

OpenAI への HTTP リクエストは、OpenAI 用の専用の `http.Client`（`Timeout` 120 秒）で送ります。各エンドポイントは `r.Context()` に deadline（`/api/interpret` 55 秒、`/api/translate` と `/api/tts` 25 秒）を付けた context を OpenAI の呼び出しに渡し（`/api/photo` は 55 秒）、クライアントの切断や deadline で残りの呼び出しをやめます。

HTTP サーバーは `http.Server` で起動し、`ReadHeaderTimeout` 10 秒、`ReadTimeout` 30 秒、`WriteTimeout` 90 秒、`IdleTimeout` 60 秒、`MaxHeaderBytes` 16 KiB を設定しています。`SIGTERM` を受けると `Shutdown()` で処理中のリクエストを最大 25 秒待ち（graceful shutdown）、それを超えたら接続を閉じます。

## 5. OpenAI API の利用箇所

| 用途 | API / endpoint | モデル指定 | 実装箇所 |
| --- | --- | --- | --- |
| 文字起こしと言語判定 | Audio Transcriptions API `/v1/audio/transcriptions` | `OPENAI_TRANSCRIBE_MODEL`、未設定時 `gpt-transcribe` | `callTranscribe` / `/api/interpret` |
| 翻訳 | Responses API `/v1/responses` | `OPENAI_MODEL`、未設定時 `gpt-6-luna` | `callOpenAI` |
| バックトランスレーション | Responses API `/v1/responses` | `OPENAI_MODEL`、未設定時 `gpt-6-luna` | `callOpenAI` |
| 音声合成 | Realtime API `/v1/realtime`（WebSocket） | `OPENAI_TTS_MODEL`、未設定時 `gpt-realtime-2.1-mini` | `openAIRealtimeTTS` / `/api/tts` |
| 写真の文字の読み取りと翻訳 | Responses API `/v1/responses` | `OPENAI_VISION_MODEL`、未設定時 `gpt-6-luna`（推論の度合いは `OPENAI_VISION_REASONING_EFFORT`、未設定時 `none`） | `callOpenAIVision` / `/api/photo` |

文字起こしは、`/api/interpret` に `transcript` がない場合だけ実行します。`OPENAI_TTS_VOICE` は未設定時 `marin` です。`OPENAI_VISION_MODEL` と `OPENAI_VISION_REASONING_EFFORT` は `docker-compose.yml` が渡していないので、Compose で起動した Backend は未設定時の値で動きます。

## 6. Docker 構成

`docker-compose.yml` は 4 つの service を定義しています。

| Service | Container | Build context | Port | 主な用途 |
| --- | --- | --- | --- | --- |
| `frontend` | `gotalk-frontend` | `./frontend` | `127.0.0.1:5173:5173` | ビルドしたファイルを配る nginx |
| `backend` | `gotalk-backend` | `./backend` | `127.0.0.1:8080:8080` | Go API server |
| `frontend-dev` | なし | `./frontend` + `Dockerfile.dev` | `127.0.0.1:5175:5173` | 開発用の Vite dev server（`profiles: ["dev"]`） |
| `backend-dev` | なし | `./backend` + `Dockerfile.dev` | なし | backend 開発用コンテナ（`profiles: ["dev"]`） |

表のコンテナの名前とポートは既定の値です。`CONTAINER_PREFIX`、`FRONTEND_PORT`、`BACKEND_PORT` で変えられます（本番では変えません。[docker.md](docker.md) の「3.1 コンテナの名前、ポート、自動起動」を参照）。`frontend` と `backend` には `restart: unless-stopped` を設定し、Docker が起動したとき（VPS の再起動の後など）に自動で起動するようにしています。`backend` には `stop_grace_period: 30s` を設定し、graceful shutdown（最大 25 秒）が終わるまで待つようにしています。`frontend` と `backend` の `ports` は host の `127.0.0.1` だけに公開しています。本番の VPS では、HTTPS を終端する nginx が `127.0.0.1:5173` と `127.0.0.1:8080` に転送するため、外からは nginx 経由でだけ届きます（前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。`frontend` の nginx は `/api/` を `http://backend:8080` に転送します。`backend` には API キー、モデルの名前、回数の制限の値が渡されます（[docker.md](docker.md) の「7. 環境変数」。`DEBUG_TRANSLATION` は渡さないため、翻訳の debug log は出力されません）。Backend のログには発話の内容を出力しません（[infrastructure.md](infrastructure.md) の「Backend のログに出力する情報」を参照）。`backend-dev` には `OPENAI_API_KEY` と `OPENAI_MODEL` が渡されます。`backend-dev` は `profiles: ["dev"]` に属しているため、サービス名を指定しない `docker compose up` では起動せず、`docker compose run --rm backend-dev ...` で使います。

Dockerfile の概要:

- `frontend/Dockerfile`: `node:22-alpine` で `npm ci` と `npm run build` を実行し、`nginxinc/nginx-unprivileged:stable-alpine` に出来上がったファイルだけをコピーして配る
- `frontend/Dockerfile.dev`: 開発用。`node:22-alpine` で Vite dev server を動かす
- `backend/Dockerfile`: `golang:1.27-alpine` で build し、`alpine:3.25` に binary をコピーして `./server` を実行する
- `backend/Dockerfile.dev`: `golang:1.27-alpine` に Go の PATH 設定を追加する

## 7. 翻訳処理フロー

```mermaid
sequenceDiagram
  participant FE as Frontend
  participant BE as Backend
  participant WH as OpenAI Audio Transcriptions API
  participant PN as Proper noun protection
  participant OA as OpenAI Responses API

  FE->>BE: POST /api/interpret audio + myLanguage + theirLanguage + speaker + optional transcript
  BE->>BE: validate request
  alt transcript is present
    BE->>BE: source = language matching speaker
  else transcript is absent
    BE->>WH: transcription with languages + prompt
    WH-->>BE: transcribed text + detected languages
    BE->>BE: match detected languages with myLanguage / theirLanguage (speaker when undecided)
  end
  BE->>BE: 固有名詞保護の適用判定
  alt protection applies and proper nouns extracted
    BE->>PN: extract proper nouns and replace placeholders
    PN-->>BE: placeholder text + entries
    BE->>OA: translate placeholder text
    OA-->>BE: translated raw text
    BE->>PN: validate placeholders, retry once if needed
    BE->>OA: back-translate translated raw text
    OA-->>BE: back-translation raw text
    BE->>PN: validate placeholders, retry once if needed
    BE->>PN: restore placeholders for display and TTS
  else no protection (incl. 0 proper nouns / Kagome failure)
    BE->>OA: translate text
    OA-->>BE: translated text
    BE->>OA: back-translate translated text
    OA-->>BE: backTranslation
  end
  BE-->>FE: text + sourceLanguage + targetLanguage + translatedText + backTranslation + ttsText
```

`/api/interpret` は、`transcript` がある場合は `speaker` に一致する言語を翻訳元、もう一方を翻訳先にします。`transcript` がない場合は文字起こしで判定した言語が `myLanguage`、`theirLanguage` のどちらに一致するかで翻訳方向を決め（決められないときは `speaker` を使う）、どちらにも一致しない場合は `language_mismatch` を返します。

`/api/translate` は、文字の入力（原文が空の状態からの入力と、原文の編集）を確定したときの翻訳で使います（本番の通訳の画面では、録音中の入力中の翻訳には使いません）。保護経路では入力文字種や名前表現と選択言語から翻訳方向を決め、保護なし経路では OpenAI Responses API に 2 言語候補から翻訳元を判定させます。保護なし経路で候補外または判定不能の場合は `language_mismatch` を返します。`/api/interpret` の保護なし経路は決めた翻訳方向のまま翻訳するため、`/api/interpret` が `language_mismatch` を返すのは 文字起こし経路の言語照合で一致しなかった場合だけです。翻訳方向の詳細は [api.md](api.md) を参照してください。

## 8. 音声処理フロー

```mermaid
sequenceDiagram
  participant User as User
  participant FE as Frontend
  participant MR as MediaRecorder
  participant Browser as Browser SpeechRecognition
  participant BE as Backend
  participant TTS as OpenAI Realtime API

  User->>FE: tap language flag to start
  FE->>FE: use the kept microphone (getUserMedia only for the first recording or after the track ended)
  FE->>MR: start recording
  FE->>Browser: start SpeechRecognition with selected speechCode
  Browser-->>FE: interim transcript (display only)

  User->>FE: tap the recording overlay (or ■) to stop
  FE->>Browser: stop SpeechRecognition
  FE->>MR: stop recording
  MR-->>FE: onstop (audio blob)
  FE->>FE: do not send when there is no transcript and the blob is smaller than 1024 bytes
  FE->>BE: POST /api/interpret audio + languages + speaker + optional transcript
  BE-->>FE: text + translatedText + backTranslation + ttsText
  User->>FE: tap speak button
  FE->>BE: POST /api/tts text (only when the text differs from the kept audio)
  BE->>TTS: synthesize speech
  TTS-->>BE: audio/wav
  BE-->>FE: audio/wav
  FE->>FE: play audio with AudioContext (keep the decoded audio for the same text)
```

マイクはページ全体で1つ持ちます（`frontend/src/audio/keptMic.ts`）。`getUserMedia({ audio: true })` でマイク入力を取得し、録音が終わったときと、画面を離れるとき（裏に回す、戻る、ページを離れる）に閉じ、次の録音で開き直します。録音は `MediaRecorder` で行い、録音ごとに作る `AudioContext` / `AnalyserNode` で音量（RMS）を測ります。測った値は診断の `level` に残します。録音中の画面の棒グラフは、音声認識の途中の文字の更新で動き、音声認識を使わないとき（iPhone など）だけ音量（`onLevel`）で動きます（[ui.md](ui.md) の「6.1 棒グラフ」）（録音の資源は `frontend/src/hooks/useKeptAudioSession.ts`）。録音と並行してブラウザの `SpeechRecognition` を動かし、認識テキストを表示と、`/api/interpret` に添える `transcript` に使います。録音終了時は、録音音声を `/api/interpret` に送ります。認識テキストがある場合は `transcript` として添え、ない場合は Backend が音声から文字起こしします。ただし、認識テキストがなく、録音のデータが 1024 バイト未満のときは送りません（[speech-flow.md](speech-flow.md) の「8.1 マイクの音が来ないときの検出」）。読み上げは `AudioContext` で鳴らします（[speech-flow.md](speech-flow.md) の「9. TTS」）。

## 9. 固有名詞保護の概要

固有名詞保護は `backend/propnoun.go` に実装されています。目的は、翻訳時に人名・地名・組織名などが意味的に翻訳されたり、存在しない固有名詞へ補正されたりするリスクを下げることです。

概要:

- 日本語の固有名詞や、条件に合う英語の名前表現を検出する
- 検出した固有名詞をプレースホルダに置き換えて OpenAI に渡す
- 翻訳後にプレースホルダを表示用・TTS 用のテキストへ復元する
- 固有名詞が抽出されない場合や Kagome を使えない場合は、固有名詞保護を使わない翻訳（保護なし経路）へフォールバックする

保護を適用する条件は `/api/interpret` と `/api/translate` で異なります。プレースホルダの形式、適用条件、検証、リトライ、復元ルールの詳細は [proper-noun-protection.md](proper-noun-protection.md) にまとめています。

## 10. バックトランスレーションの概要

GoTalk は翻訳文だけでなく、翻訳文を元の言語へ戻したバックトランスレーションも返します。Frontend はこれを翻訳カード内に表示し、利用者が「相手にどう伝わるか」を確認できるようにしています。

Backend では翻訳後に別 prompt でバックトランスレーションを実行します。固有名詞保護が有効な場合は、保護された表現を復元したうえでレスポンスに含めます。

## 11. API 構成

| Method | Path | 概要 |
| --- | --- | --- |
| `GET` | `/health` | Backend のヘルスチェック |
| `POST` | `/api/tts` | テキストを受け取り、読み上げ音声 `audio/wav` を返す |
| `POST` | `/api/interpret` | 録音音声、2 言語、話者、任意の認識テキストを受け取り、原文、翻訳、バックトランスレーションを返す |
| `POST` | `/api/translate` | テキストと 2 言語を受け取り、翻訳とバックトランスレーションを返す |
| `POST` | `/api/photo` | 写真（JPEG）と 2 言語を受け取り、写真の中の文字を行ごとに読み取って訳した結果を返す |

各 API の request / response / error の詳細は [api.md](api.md) を参照してください。

## 12. CI / GitHub Actions の概要

GitHub Actions は以下の workflow で構成されています。

| Workflow | Trigger | 概要 |
| --- | --- | --- |
| `.github/workflows/ci.yml` | `push` to `main`, `pull_request` | Frontend lint / test / coverage / build、Backend gofmt / vet / test / build、反映の仕組みのテスト |
| `.github/workflows/cd.yml` | `workflow_dispatch` | ステージングで確かめたものを、`production` Environment の許可の後に、照合してから本番に反映 |
| `.github/workflows/cd-staging.yml` | `workflow_dispatch` | `main` にあるコミットのイメージを build し、ステージングに反映 |
| `.github/workflows/codex-review-request.yml` | PR comment, PR synchronize | `@codex review` コメントと Bot 結果コメントをもとに `review-pending` / `merge-ready` / `merge-blocked` ラベルを管理 |

CI の実装では Frontend は Node.js 22 をセットアップしています。Backend は `setup-go` の `go-version: "1.27"` と `check-latest: true` で、1.27 系の最新パッチをセットアップします。`backend/go.mod` の `go 1.26.0` は必要な最低バージョンです。Backend job は `go vet` の前に `gofmt -l .` で整形されていないファイルがないことを確認します。本番とステージングの反映は手動で起動したときだけ始まり、共通の `concurrency` の group（`gotalk-vps-deploy`）で1つずつ行います。イメージは CD (staging) が `docker build --pull` で1回だけ build し、本番は同じものを使います（[ci-cd.md](ci-cd.md) を参照）。

CI/CD の詳細は [CI/CD](ci-cd.md) を参照してください。

## 13. 関連ドキュメントへのリンク

- [README](../README.md)
- [ローカル開発](development.md)
- [テスト](testing.md)
- [CI/CD](ci-cd.md)
- [インフラ構成](infrastructure.md)
- [バックアップ](backup.md)
- [音声処理フロー](speech-flow.md)
- [翻訳処理フロー](translation-flow.md)
- [固有名詞保護](proper-noun-protection.md)
- [Backend API](api.md)
- [Docker 構成](docker.md)
