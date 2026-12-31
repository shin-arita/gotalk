# Development

## 1. 開発環境概要

GoTalk の標準開発環境は Docker Compose です。`docker-compose.yml` には次の 3 service が定義されています。

| Service | 役割 | Port | 主な用途 |
| --- | --- | --- | --- |
| `frontend` | ビルドしたファイルを配る nginx（本番と同じ） | `127.0.0.1:5173:5173` | 本番と同じ形での確認 |
| `frontend-dev` | React / TypeScript / Vite の開発サーバー（`profiles: ["dev"]`） | `127.0.0.1:5175:5173` | ソースを変えながらの開発 |
| `backend` | Go の API server | `127.0.0.1:8080:8080` | 文字起こし、翻訳、バックトランスレーション、TTS |
| `backend-dev` | Go 開発用コンテナ（`profiles: ["dev"]`） | なし | `gofmt`、`go test`、`go build` などの Backend 開発コマンド |

通常の動作確認では `frontend` と `backend` を起動します。`backend-dev` は通常運用で常時起動する service ではなく、Backend の開発コマンドを実行するために使います。

表のポートは既定の値です。host 側のポートは `FRONTEND_PORT`、`BACKEND_PORT` で変えられます（[docker.md](docker.md) の「3.1 コンテナの名前、ポート、自動起動」を参照）。

`frontend` と `backend` には `restart: unless-stopped` を設定しています。開発中のマシンでも、`docker compose up` で起動したまま止めていないコンテナは、Docker（Docker Desktop など）が起動し直したときに自動で起動します。自動で起動させたくない場合は、使い終わったら `docker compose stop` か `docker compose down` で止めてください。

`frontend` と `backend` の `ports` は host の `127.0.0.1` だけに公開しています。開発中のマシンからは `http://localhost:5173` と `http://localhost:8080` でアクセスできますが、同じ LAN の別の端末（スマートフォンなど）から、開発中のマシンの LAN 側のアドレスで接続することはできません（Docker Engine のバージョンなどの前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。macOS などで `localhost` が IPv6 の `::1` に先に解決される環境でも、curl やブラウザは `::1` への接続に失敗した後に `127.0.0.1` へ接続し直すため、`http://localhost:5173` と `http://localhost:8080` はこれまでどおり使えます。`http://[::1]:8080` のように IPv6 のアドレスを直接指定した場合は接続できません。`localhost` を IPv4 にフォールバックしないツールでは、`127.0.0.1` を指定してください。

### 実機（スマートフォンなど）での確認

LAN の `http://<開発中のマシンの IP>:5173` は、もともと音声機能の確認には使えませんでした。マイク（`getUserMedia`）は secure context（HTTPS か `localhost`）でしか使えず、LAN の IP アドレスへの HTTP は secure context にならないためです。

実機で音声機能を確認する場合は、開発中のマシン（ホスト）で cloudflared の tunnel を動かし、`127.0.0.1:5173`（`frontend`。ビルドしたファイルを配る nginx）を origin にします。開発用サーバー（`frontend-dev`、`5175`）は、外から見える形にしません。

```bash
docker compose up -d --build frontend backend
cloudflared tunnel --url http://127.0.0.1:5173
```

表示された `https://<ランダムな名前>.trycloudflare.com` を実機のブラウザで開きます。HTTPS なのでマイクを使えます。`/api` は `frontend` の nginx が `backend` に転送します。ソースを変えたら、`docker compose up -d --build frontend` でビルドし直します。Vite の開発サーバーは、知らない host 名からの接続を断るので、tunnel の先にしても表示されません（[docker.md](docker.md) の「4.1 frontend-dev」を参照）。

cloudflared は、コンテナではなくホスト上で動かしてください。コンテナの中では `127.0.0.1` がそのコンテナ自身を指すため、ホストの `127.0.0.1:5173` には届きません。

この方法（Cloudflare の Quick Tunnel）で発行される URL には、次の注意があります。

- URL を知っている人は、誰でも画面にアクセスできます。`/api` も `backend` に転送されるため、開発者の `OPENAI_API_KEY` を使う Backend にも届きます。URL が漏れると、第三者のリクエストで OpenAI の利用料が発生する可能性があります。URL を共有しないでください
- 確認が終わったら、`cloudflared` を止めてください。Cloudflare のドキュメントにあるとおり、`cloudflared` のプロセスを止めると URL は使えなくなります
- アクセスできる人を制限したい場合は、Cloudflare のドキュメント（Quick Tunnels の「Restrict access by email」）にある `--allowed-mail` を使えます。指定したメールアドレスに届くワンタイム PIN で認証した人だけがアクセスできます。`--allowed-mail` をくり返し指定すると複数のアドレスを、`*@example.com` の形でドメインのすべてのアドレスを許可できます。この認証は対話的なブラウザでのアクセスが前提です
- `--allowed-mail` は cloudflared 2026.9.2 以降で使えます。Cloudflare のドキュメントには最低バージョンが書かれていませんが、cloudflared の `RELEASE_NOTES` の 2026.9.2 に「chore: Enable --allowed-mail flag and mac runners」とあります。また、2026.10.0 には「VULN-141859: Normalize request path when using access rules」（アクセスの規則を使うときのリクエストのパスの正規化）の修正が入っています。そのため、アクセスの制限に使う場合は 2026.10.0 以降を使ってください。`cloudflared --version` でバージョンを確認できます

```bash
cloudflared tunnel --url http://127.0.0.1:5173 --allowed-mail you@example.com
```

`frontend-dev` には `VITE_BACKEND_URL=http://backend:8080` が設定されます。Vite の proxy により、Frontend からの `/api` request は Backend service に転送されます。

## 2. 必要ソフトウェア

Docker Compose で開発する場合に必要なものは次のとおりです。

- Docker
- Docker Compose
- OpenAI API キー

ホスト上で個別に Frontend / Backend コマンドを実行する場合は、次も必要です。

- Frontend: Node.js 22
- Backend: Go 1.27（`backend/go.mod` の最低は 1.26）

Dockerfile では Frontend に `node:22-alpine`、Backend に `golang:1.27-alpine` を使っています。

## 3. 初回セットアップ

Repository を clone します。

```bash
git clone <repository-url>
cd gotalk
```

Repository root に `.env` を作成し、OpenAI API キーを設定します。

```env
OPENAI_API_KEY=sk-...
OPENAI_MODEL=gpt-6-luna
```

`.env` を読むのは Docker Compose の変数置換だけで、Backend 自身は `.env` を読み込みません（`backend/main.go` は `os.Getenv` で環境変数を読むだけです）。`docker-compose.yml` は、API キー、翻訳・文字起こし・読み上げのモデル、回数の制限の値を `backend` に渡します（一覧は [docker.md](docker.md) の「7. 環境変数」）。

`OPENAI_VISION_MODEL`、`OPENAI_VISION_REASONING_EFFORT`、`DEBUG_TRANSLATION` は `docker-compose.yml` が backend に渡していないため、`.env` に書いても反映されず、Backend の既定値が使われます。これらはホスト上で Backend を直接実行する場合に、シェルの環境変数として渡したときだけ反映されます。（6 章を参照）

Image を build します。

```bash
docker compose build
```

`frontend` と `backend` を起動します。

```bash
docker compose up frontend backend
```

background で起動する場合は次を使います。

```bash
docker compose up -d frontend backend
```

`backend-dev` には `profiles: ["dev"]` が付いているため、サービス名を指定しない `docker compose up` でも `backend-dev` は build・起動の対象にならず、`frontend` と `backend` だけが起動します。

## 4. 起動方法

### 通常起動

通常のアプリケーション確認では `frontend` と `backend` を起動します。

```bash
docker compose up frontend backend
```

build も同時に行う場合:

```bash
docker compose up --build frontend backend
```

停止:

```bash
docker compose down
```

ログ確認:

```bash
docker compose logs -f
```

### backend-dev 利用

`backend-dev` は Backend 開発コマンド用です。`./backend` が container の `/app` に mount されます。`./frontend/src/languages.ts` も、読み取りだけで `/frontend/src/languages.ts` に mount します。Backend のテスト（`TestSupportedLanguagesMatchFrontend`）が `../frontend/src/languages.ts` を読み、Backend の対応言語が Frontend の言語の一覧と一致するかを確かめるためです。`backend-dev` は `profiles: ["dev"]` に属していますが、`docker compose run` でサービス名を指定すれば `--profile` を付けずに実行できます。

`backend-dev` は既定のコマンドを持たないため、`docker compose run` では必ず実行するコマンドを指定してください。`docker compose up` では使えません（`--profile dev` を付けた場合や `COMPOSE_PROFILES=dev` を設定した場合も含めて失敗します）。理由と失敗する操作の詳細は [docker.md](docker.md) の「6. backend-dev」を参照してください。

```bash
docker compose run --rm backend-dev gofmt -w .
docker compose run --rm backend-dev go test ./...
docker compose run --rm backend-dev go build -o /tmp/gotalk-backend .
```

`backend-dev` は port を公開していません。API server として通常起動する service は `backend` です。

## 5. 動作確認

### Frontend

ブラウザで Frontend を確認します。

```text
http://localhost:5173
```

### Backend health

Backend の health check を確認します。

```bash
curl http://localhost:8080/health
```

Response:

```json
{"status":"ok"}
```

### 翻訳 API

`/api/translate` は JSON request を受け取り、翻訳、バックトランスレーション、TTS 用テキストを JSON で返します。

```bash
curl -s http://localhost:8080/api/translate \
  -H "Content-Type: application/json" \
  -d '{
    "text": "こんにちは",
    "languages": [
      { "id": "ja", "label": "Japanese" },
      { "id": "en", "label": "English" }
    ]
  }'
```

`OPENAI_API_KEY` が未設定の場合、翻訳 API は `translation service unavailable` を返します。

### 確定翻訳 API

`/api/interpret` は `multipart/form-data` で録音音声と言語情報を受け取り、原文、翻訳、バックトランスレーション、TTS 用テキストを JSON で返します。`transcript` を付けた場合は、そのテキストを `speaker` の言語から翻訳します。

```bash
curl -s http://localhost:8080/api/interpret \
  -F "audio=@recording.wav" \
  -F 'myLanguage={"id":"ja","label":"Japanese"}' \
  -F 'theirLanguage={"id":"en","label":"English"}' \
  -F "speaker=ja" \
  -F "transcript=こんにちは"
```

`transcript` を付けない場合は、Backend が `audio` の音声を OpenAI の音声文字起こし API に送り、言語判定と文字起こしを行ってから翻訳します。`audio` は 16kHz・モノラル・16ビットの WAV で送ります（`ffmpeg -i 録音 -ac 1 -ar 16000 -fflags +bitexact -flags:a +bitexact recording.wav` で作れます）。`transcript` を付けた場合は空のファイルでもかまいません。

`OPENAI_API_KEY` が未設定の場合、確定翻訳 API は `service unavailable` を返します。

### TTS

`/api/tts` は JSON request を受け取り、成功時に `audio/wav` を返します。

```bash
curl -s http://localhost:8080/api/tts \
  -H "Content-Type: application/json" \
  -d '{"text":"Hello"}' \
  -o /tmp/gotalk-tts.mp3
```

`OPENAI_API_KEY` が未設定の場合、TTS API は `service unavailable` を返します。

## 6. Backend 開発

Backend の通常起動 service は `backend` です。Backend の開発コマンドは `backend-dev` で実行できます。

Format:

```bash
docker compose run --rm backend-dev gofmt -w .
```

Test:

```bash
docker compose run --rm backend-dev go test ./...
```

Build:

```bash
docker compose run --rm backend-dev go build -o /tmp/gotalk-backend .
```

ホスト上で実行する場合:

```bash
cd backend
gofmt -w .
go test ./...
go build -o /tmp/gotalk-backend .
```

Backend は `:8080` で HTTP server を起動します。`OPENAI_API_KEY`、`OPENAI_MODEL`、`OPENAI_TRANSCRIBE_MODEL`、`DEBUG_TRANSLATION` は `backend/main.go` で、`TTS_PROVIDER`、`OPENAI_TTS_MODEL`、`OPENAI_TTS_VOICE` は `backend/tts.go` で、回数の制限の値は `backend/ratelimit.go` で、`OPENAI_VISION_MODEL`、`OPENAI_VISION_REASONING_EFFORT` は `backend/photo.go` で、`os.Getenv` により参照されます。

Backend は `.env` を読み込まないため、ホスト上で Backend を起動する場合は、必要な環境変数をシェルで渡します。

```bash
cd backend
export OPENAI_API_KEY=sk-...
# 必要に応じて設定します（未設定時は Backend の既定値を使います）
export OPENAI_MODEL=gpt-6-luna
export OPENAI_TTS_MODEL=gpt-realtime-2.1-mini
export OPENAI_TTS_VOICE=marin
export OPENAI_TRANSCRIBE_MODEL=gpt-transcribe
export QUOTA_FILE=/tmp/gotalk-quota.json # 必須。既定の /data に書けないと、API が 503 になる
export OPENAI_VISION_MODEL=gpt-6-luna
export OPENAI_VISION_REASONING_EFFORT=none
# 翻訳の debug log が必要なときだけ設定します（下の「Backend の debug log」を参照）
# export DEBUG_TRANSLATION=true
go run .
```

`OPENAI_VISION_MODEL`、`OPENAI_VISION_REASONING_EFFORT` を反映できるのは、この方法で起動した場合だけです。

### Backend の debug log

`DEBUG_TRANSLATION=true` のときだけ、Backend は翻訳処理の debug log（`[DEBUG_TRANSLATION]` で始まる行）を出力します。未設定や `true` 以外の値のときは出力しません。

debug log には、受信したテキスト、翻訳 prompt、OpenAI の応答、固有名詞の保護マップなど、発話の内容がそのまま含まれます。ローカルでの調査のときだけ使い、本番では有効にしないでください。通常のログに出力する情報は [infrastructure.md](infrastructure.md) の「Backend のログに出力する情報」を参照してください。

`docker-compose.yml` は `DEBUG_TRANSLATION` を `backend` に渡していません。そのため、`.env` に `DEBUG_TRANSLATION=true` を書いても `backend` には渡らず、debug log は出力されません。ローカルで有効にする方法は次のどちらかです。

1. ホストで Backend を直接実行する場合は、上の例のように、シェルで `export DEBUG_TRANSLATION=true` を設定してから `go run .` を実行します
2. Docker Compose で動かす場合は、リポジトリにコミットしない一時的な override ファイルで渡します

```bash
cat > /tmp/gotalk-debug.yml <<'YAML'
services:
  backend:
    environment:
      - DEBUG_TRANSLATION=true
YAML
docker compose -f docker-compose.yml -f /tmp/gotalk-debug.yml up -d
docker compose logs -f backend
```

override ファイルは、`docker-compose.override.yml` などの名前でリポジトリのディレクトリ（`docker-compose.yml` と同じディレクトリ）に置かないでください。Compose は、`-f` を指定しない場合、`docker-compose.yml` と同じディレクトリにある override ファイルを自動で読み込みます（Docker のドキュメント「Merge Compose files」。手元の Docker Compose v5.1.0 では、`docker-compose.override.yml`、`docker-compose.override.yaml`、`compose.override.yml`、`compose.override.yaml` のどれも自動で読み込まれることを確認しました）。消し忘れると、`DEBUG_TRANSLATION` が有効なまま起動します。これらのファイル名は `.gitignore` にも入っていないため、コミットされるおそれもあります。本番の CD も VPS の作業ツリー（`~/gotalk`）で `docker compose` を実行するため、そこに置いた override ファイルも同じく読み込まれます。

調査が終わったら、override ファイルを付けずに `docker compose up -d` を実行して `backend` を作り直し、debug log を止めます。override ファイルの `backend` は通常どおり `frontend` の nginx から届くため、画面からの操作で debug log を確認できます。

## 7. Frontend 開発

開発中の Frontend は、`frontend-dev` service の Vite dev server（ http://localhost:5175 ）で動かします（`docker compose up -d backend frontend-dev`）。`./frontend:/app` と `/app/node_modules` が mount されます。`frontend` service はビルドしたファイルを配るので、変更を反映するには `docker compose up -d --build frontend` が要ります。

ホスト上で Frontend コマンドを実行する場合:

```bash
cd frontend
npm install
```

Test:

```bash
npm test
```

Build:

```bash
npm run build
```

その他、`frontend/package.json` には `npm run dev`、`npm run lint`、`npm run test:watch`、`npm run test:coverage`、`npm run preview` が定義されています。

## 8. 注意点

- 録音音声は録音終了のたびに Backend の `/api/interpret` に送信します（認識テキストがなく、録音のデータが 1024 バイト未満のときは送りません。[speech-flow.md](speech-flow.md) の「8.1 マイクの音が来ないときの検出」）。Frontend の `SpeechRecognition` / `webkitSpeechRecognition` の認識テキストが得られた場合は `transcript` として同じリクエストに添え、Backend はそのテキストを翻訳します。得られなかった場合は Backend が OpenAI の音声文字起こし API で文字起こしします。
- Backend API は `/health`、`/api/tts`、`/api/interpret`、`/api/translate` の 4 本です。
- TTS は Backend の `/api/tts` から OpenAI Realtime API を呼び出し、`audio/wav` を返します。
- `http://localhost:5173/#tts-test` を開くと `TtsTestPage` が表示されます。ブラウザの `speechSynthesis`（Web Speech API の音声合成）で日本語とタイ語の発声、`getVoices()` の一覧、発声イベントのログを確認するための開発確認用ページです。Backend の `/api/tts` は使いません。通常の利用画面とは独立しています。
- URL の query に `diag` を付けて開くと（例：`http://localhost:5173/?diag`、`https://staging.gotalk.chiemaru.com/?diag`。値は見ません）、通訳の画面の下に診断の表示（「更新」「コピー」）が出ます。「コピー」で、録音ごとの記録（`sessions`）、出来事（`events`。読み上げの時間の記録や、音の扱いの宣言の結果を含みます）、マイクの記録（`keptMic`）を JSON でクリップボードに写せます。不具合を調べるとき（読み上げが鳴らない、録音が空になるなど）に使います。`sessions` と `events` は通訳の画面ごとなので、言語の選択に戻る前に写してください。詳しくは [testing.md](testing.md) の「診断の表示（?diag）」に書いています。`?diag` がないときは何も出ません。前の `?exp=` は何もしません。

## 関連ドキュメント

- [architecture.md](architecture.md)
- [docker.md](docker.md)
