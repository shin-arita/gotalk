# Docker

## 1. 概要

GoTalk の Docker 構成は `docker-compose.yml` で定義されています。現在の service は次の 4 つです。

- `frontend`
- `backend`
- `frontend-dev`
- `backend-dev`

`frontend` は、ビルドしたファイルだけを nginx で配る Frontend service です。Vite の開発用サーバーは公開する環境では動かしません。`frontend-dev` は、手元の開発だけで使う Vite dev server です。`backend` は Go API server を起動する Backend service です。`backend-dev` は Backend ディレクトリを mount して Go tooling を実行するための開発用 service です。

ステージングでは、`docker-compose.yml` に `docker-compose.staging.yml`（ステージングだけで使う override）を重ねて使います（3.2 を参照）。

通常のアプリケーション実行では `frontend` と `backend` が接続します。`backend-dev` は `profiles: ["dev"]` に属しており、サービス名を指定しない `docker compose up` の対象になりません。通常運用で常時起動する service ではなく、Backend の開発作業で `docker compose run` によりコマンドを指定して使うための service です。

## 2. 全体構成

```mermaid
flowchart LR
  Compose[Docker Compose]

  subgraph Services[Compose services]
    Frontend[frontend<br/>nginx（ビルドしたファイル）<br/>127.0.0.1:5173:5173]
    Backend[backend<br/>Go API server<br/>127.0.0.1:8080:8080]
    FrontendDev[frontend-dev<br/>Vite dev server<br/>127.0.0.1:5175:5173<br/>profile: dev]
    BackendDev[backend-dev<br/>Go development container<br/>profile: dev]
  end

  OpenAI[OpenAI API<br/>Responses API / Audio Transcriptions API / Realtime API]

  Compose --> Frontend
  Compose --> Backend
  Compose -.->|docker compose run で利用| BackendDev

  Compose -.->|--profile dev| FrontendDev
  Frontend -->|/api/ を http://backend:8080 へ| Backend
  FrontendDev -.->|Vite proxy| Backend
  Backend -->|transcription / translation / back translation / TTS| OpenAI
  BackendDev -.->|manual go commands<br/>mounted ./backend| Backend
```

`frontend` は `depends_on` で `backend` に依存します。`frontend` の nginx（`frontend/nginx.conf`）は `/api/` を `http://backend:8080` に転送します。`frontend-dev` では、Vite proxy が `VITE_BACKEND_URL`（未設定の場合は `http://localhost:8080`）に転送します。

## 3. docker-compose 構成

`docker-compose.yml` は `services` と、1日と1か月の枠を保存する volume `gotalk-quota` を定義しています。明示的な top-level `networks` は定義されていません。

| Service | profiles | image | build | ports | environment | volumes | network |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `frontend` | 定義なし | 定義なし | `context: ./frontend` | `127.0.0.1:${FRONTEND_PORT:-5173}:5173` | 定義なし | 定義なし（`read_only`、`tmpfs: /tmp`） | Compose default network |
| `frontend-dev` | `["dev"]` | 定義なし | `context: ./frontend`, `dockerfile: Dockerfile.dev` | `127.0.0.1:5175:5173` | `VITE_BACKEND_URL=http://backend:8080` | `./frontend:/app`, `/app/node_modules` | Compose default network |
| `backend` | 定義なし | 定義なし | `context: ./backend` | `127.0.0.1:${BACKEND_PORT:-8080}:8080` | 「7. 環境変数」を参照 | `gotalk-quota:/data` | Compose default network |
| `backend-dev` | `["dev"]` | 定義なし | `context: ./backend`, `dockerfile: Dockerfile.dev` | 定義なし | `OPENAI_API_KEY`, `OPENAI_MODEL`, `QUOTA_FILE=/tmp/quota.json` | `./backend:/app`, `./frontend/src/languages.ts:/frontend/src/languages.ts:ro` | Compose default network |

`frontend` には `depends_on: backend` が設定されています。`frontend` と `backend` には `container_name` と `restart: unless-stopped` が設定されています（3.1 を参照）。`backend-dev` には `profiles: ["dev"]` と `entrypoint: [""]` が設定されています。

`profiles` を持たない `frontend` と `backend` は常に有効です。`frontend-dev` と `backend-dev` は `dev` profile が有効なときだけ Compose の対象になるため、サービス名を指定しない `docker compose build`、`docker compose up` では `frontend` と `backend` だけが build・起動されます。`docker compose config --services` には `frontend` と `backend` だけが表示され、`docker compose --profile dev config --services` では `frontend-dev` と `backend-dev` も表示されます。

### 3.1 コンテナの名前、ポート、自動起動

`frontend` と `backend` のコンテナの名前と、host 側のポートは、Compose の変数で変えられます。変数を指定しないときの既定は、今の本番の値です。

| 変数 | 使う箇所 | 既定 |
| --- | --- | --- |
| `CONTAINER_PREFIX` | `container_name: ${CONTAINER_PREFIX:-gotalk}-frontend`、`${CONTAINER_PREFIX:-gotalk}-backend` | `gotalk`（コンテナの名前は `gotalk-frontend`、`gotalk-backend`） |
| `FRONTEND_PORT` | `frontend` の `ports` の host 側（`127.0.0.1:${FRONTEND_PORT:-5173}:5173`） | `5173` |
| `BACKEND_PORT` | `backend` の `ports` の host 側（`127.0.0.1:${BACKEND_PORT:-8080}:8080`） | `8080` |

変えられるのは host 側のポートだけです。コンテナの中のポート（`frontend` の `5173`、`backend` の `8080`）と、`frontend` から Backend への接続先（`http://backend:8080`）は変わりません。どの値でも、ポートは host の `127.0.0.1` だけに公開します。

本番とステージングでは、CD がこの 3 つの変数を決めて渡します（値は [ci-cd.md の「サーバーのフォルダ」](ci-cd.md#サーバーのフォルダ) を参照）。サーバーの `.env` に書いても使われません。

`frontend` と `backend` には `restart: unless-stopped` を設定しています。CD で反映するときは、確かめが済むまで `no` にし、済んだら `unless-stopped` にします。Docker が起動したとき（VPS の再起動の後など）や、コンテナのプロセスが終了したときに、Docker がコンテナを自動で起動します。`docker compose stop` などで止めたコンテナは、Docker が起動し直しても自動では起動しません。`backend-dev` には設定していません。

### 3.2 ステージングの override（`docker-compose.staging.yml`）

`docker-compose.staging.yml` は、ステージングだけで使う override です。本番と開発環境では使いません。

```yaml
services:
  frontend:
    mem_limit: 256m
  backend:
    mem_limit: 128m
    environment:
      - APP_ENV=staging
      - STAGING_PASSWORD=${STAGING_PASSWORD:?}
```

ステージングは本番と同じ VPS で動かすため、ステージングのコンテナが使うメモリに上限を付けます。`APP_ENV=staging` のとき、Backend は合言葉から作った期限付きの印がない `/api/` を断ります（[server-setup.md の「5. ステージングの合言葉」](server-setup.md#5-ステージングの合言葉)）。合言葉がないと、CD は反映の前に止まります。

CD がステージングに反映するときに、`docker-compose.yml` に重ねます。プロジェクトの名前、コンテナの名前、ポートは CD が渡します。ステージングの `.env` には、`OPENAI_API_KEY`（ステージング専用のキー）と `STAGING_PASSWORD`（20 文字以上の合言葉）と、要るときだけ `OPENAI_MODEL` を書きます。

### 3.3 反映の override（`deploy/compose.release.yml`）

CD が本番とステージングの両方で重ねます。build とホストのフォルダのマウントを外し、ステージングで確かめたイメージだけを起動します。手元の開発では使いません。

ステージングの全体の構成と deploy の手順は、[ci-cd.md の「4. ステージング」](ci-cd.md#4-ステージング) を参照してください。

## 4. frontend

`frontend` service は `frontend/Dockerfile` から build されます。

`frontend/Dockerfile` はマルチステージビルドです。

| Stage | ベースイメージ | 内容 |
| --- | --- | --- |
| builder | `node:22-alpine` | `npm ci` の後に `npm run build` を実行する |
| runtime | `nginxinc/nginx-unprivileged:stable-alpine` | 出来上がったファイル（`dist`）と `frontend/nginx.conf` だけを copy し、一般ユーザーの nginx が `5173` で配る |

動くコンテナには、ソース、Node.js、npm のパッケージが入りません。ルートのファイルシステムは読み取り専用で（書けるのは `tmpfs` の `/tmp` だけ）、Linux の capability をすべて外し、host のフォルダもつなぎません。ないファイルへのアクセスには 404 を返します。

Compose では host の `127.0.0.1:5173`（`FRONTEND_PORT` で変えられる。既定は `5173`）を container の `5173` に bind します。host の loopback アドレス（`127.0.0.1`）だけに公開するため、host の外（LAN やインターネット）からは `5173` に接続できません（前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。

```yaml
ports:
  - "127.0.0.1:${FRONTEND_PORT:-5173}:5173"
```

### 4.1 frontend-dev（開発用）

`frontend-dev` は `frontend/Dockerfile.dev` から build し、Vite dev server を `127.0.0.1:5175` で動かします。`./frontend:/app` を mount するので、ソースの変更がすぐ画面に反映されます。**開発中のマシンだけで使い、公開する環境では起動しません**（Vite dev server は公開を想定して作られておらず、弱点が見つかると、中のファイルを読まれるなどの恐れがあります）。

```bash
docker compose up -d backend frontend-dev
```

Vite の開発サーバーは、知らないホスト名（`Host` ヘッダ）からの接続を断ります。`frontend/vite.config.ts` の `server.allowedHosts` は設定せず、外から見えるホスト名を1つも許しません。実機での確認には、ビルドしたファイルを配る `frontend`（`5173`）を使います（[development.md](development.md) の「実機（スマートフォンなど）での確認」を参照）。

## 5. backend

`backend` service は `backend/Dockerfile` から build されます。

`backend/Dockerfile` はマルチステージビルドです。

| Stage | ベースイメージ | 内容 |
| --- | --- | --- |
| builder | `golang:1.27-alpine` | `go.mod` と `go.sum` を copy し、`go mod download` 後に source を copy して `go build -o server .` を実行する |
| runtime | `alpine:3.25` | builder stage の `/app/server` を copy して `./server` を実行する |

runtime stage の working directory は `/app` です。`EXPOSE 8080` が定義され、Compose では host の `127.0.0.1:8080`（`BACKEND_PORT` で変えられる。既定は `8080`）を container の `8080` に bind します。`frontend` と同じく、host の外からは `8080` に接続できません（前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。

```yaml
ports:
  - "127.0.0.1:${BACKEND_PORT:-8080}:8080"
```

`backend` には OpenAI API 呼び出しに使う環境変数が渡されます。

```yaml
environment:
  - OPENAI_API_KEY=${OPENAI_API_KEY}
  - OPENAI_MODEL=${OPENAI_MODEL:-gpt-6-luna}
  # ほかは「7. 環境変数」を参照
```

1日と1か月の枠の使用量は、volume `gotalk-quota` の `/data/quota.json` に保存します。コンテナを作り直しても引き継ぎます。

`backend` には `stop_grace_period: 30s` を設定しています。Backend は `SIGTERM` を受けると、処理中のリクエストを最大 25 秒待ってから終了するので（graceful shutdown）、Docker Compose の停止の猶予（既定は 10 秒）をそれより長くしています。

```yaml
stop_grace_period: 30s
```

`DEBUG_TRANSLATION` は `backend` に渡していません。そのため、Compose で起動した `backend` は翻訳の debug log を出力しません（[development.md](development.md) の「Backend の debug log」を参照）。

Backend は OpenAI Audio Transcriptions API で文字起こしと言語判定を行い、OpenAI Responses API で翻訳とバックトランスレーションを行い、OpenAI Realtime API で TTS を行います。OpenAI API key は Backend 側の環境変数として扱われます。

## 6. backend-dev

`backend-dev` service は `backend/Dockerfile.dev` から build されます。

| 項目 | 内容 |
| --- | --- |
| Dockerfile | `backend/Dockerfile.dev` |
| ベースイメージ | `golang:1.27-alpine` |
| PATH 設定 | `/etc/profile.d/go.sh` に `/go/bin:/usr/local/go/bin:$PATH` を設定 |
| Working directory | `/app` |
| volume | `./backend:/app`、`./frontend/src/languages.ts:/frontend/src/languages.ts:ro` |
| ports | 定義なし |
| profiles | `["dev"]` |
| entrypoint | `[""]` |

`backend-dev` は Backend の開発用途の service です。`./backend` を `/app` に mount するため、Backend の source に対して Go command を実行できます。`./frontend/src/languages.ts` も、読み取りだけで `/frontend/src/languages.ts` に mount します。Backend のテスト（`TestSupportedLanguagesMatchFrontend`）が `../frontend/src/languages.ts` を読み、Backend の対応言語が Frontend の言語の一覧と一致するかを確かめるためです。Compose 上では `ports` が定義されておらず、通常運用で常時起動する API server service ではありません。

`backend-dev` は `profiles: ["dev"]` に属しているため、サービス名を指定しない `docker compose up` では起動しません。`docker compose run` でサービス名を指定すると、`--profile dev` を付けなくても実行できます。

`backend-dev` は `entrypoint: [""]` を指定しており、Compose で `entrypoint` を指定するとイメージ既定の `CMD` も使われないため、既定のコマンドを持ちません。そのため `docker compose run` では必ず実行するコマンドを指定してください。コマンドなしの `docker compose run --rm backend-dev` や、サービス名を指定した `docker compose up backend-dev` は、`no command specified` でコンテナを作成できずに失敗します。`--profile dev` を付けた `docker compose up` や、`COMPOSE_PROFILES=dev` を設定した状態（シェルの環境変数、または Compose が読むプロジェクトの `.env`）での `docker compose up` も同じ理由で失敗し、同時に作り直していた `backend` が起動しないまま残ることがあります。`backend-dev` は `docker compose run` だけで使ってください。

利用例:

```bash
docker compose run --rm backend-dev gofmt -w .
docker compose run --rm backend-dev go test ./...
```

`backend-dev` には `OPENAI_API_KEY`、`OPENAI_MODEL`、`QUOTA_FILE` が渡されます。`DEBUG_TRANSLATION` は `backend` と同じく `backend-dev` にも定義されていません。

## 7. 環境変数

現在の Docker 構成と関連する実装で使われている環境変数は次のとおりです。

| 環境変数 | 設定箇所 | 用途 | 未設定時 |
| --- | --- | --- | --- |
| `OPENAI_API_KEY` | Compose が `backend`、`backend-dev` に `${OPENAI_API_KEY}` を渡す | Backend から OpenAI API を呼び出すための API key | `/api/tts`、`/api/interpret` は HTTP 500 `service unavailable`、`/api/translate` は HTTP 500 `translation service unavailable` を返す |
| `OPENAI_MODEL` | Compose が `backend`、`backend-dev` に `${OPENAI_MODEL:-gpt-6-luna}` を渡す | 翻訳とバックトランスレーションに使う model | `gpt-6-luna` |
| `OPENAI_TRANSCRIBE_MODEL` | Compose が `backend` に渡す | `/api/interpret` の文字起こしと言語判定に使う model | `gpt-transcribe` |
| `TTS_PROVIDER` | Compose が `backend` に渡す | 読み上げの提供元（今は `openai` だけ） | `openai` |
| `OPENAI_TTS_MODEL` | Compose が `backend` に渡す | 読み上げの model（Realtime API で使えるもの） | `gpt-realtime-2.1-mini` |
| `OPENAI_TTS_VOICE` | Compose が `backend` に渡す | 読み上げの voice | `marin` |
| `DAILY_QUOTA_UNITS`、`RATE_LIMIT_PER_MINUTE`、`RATE_LIMIT_BURST`、`MAX_CONCURRENT_REQUESTS`、`MONTHLY_QUOTA_UNITS` | Compose が `backend` に渡す | 回数の制限（[rate-limit-design.md](rate-limit-design.md) の「10. 実装で決めた値」） | 同左の既定値 |
| `TRUST_PROXY_IP_HEADER`、`TRUSTED_PROXY_CIDRS`、`IP_RATE_LIMIT_*` | Compose が `backend` に渡す | IP ごとの制限。サーバーでは `deploy/compose.release.yml` が有効にし、`.env` では外せない | 無効 |
| `QUOTA_FILE` | Compose が `backend` に `/data/quota.json`（volume `gotalk-quota`）、`backend-dev` に `/tmp/quota.json` を渡す | 1日と1か月の枠の使用量を保存するファイル。書けないと、OpenAI を使う API は 503 になる | `/data/quota.json` |
| `DEBUG_TRANSLATION` | Compose では渡さない（`backend`、`backend-dev` とも）。ローカルでの調査のときだけ、ホストで Backend を直接実行するときのシェルの環境変数か、一時的な Compose の override ファイルで渡す | 翻訳 debug log の出力制御。`true` のときだけ出力する。debug log は発話の内容を含むため、本番では有効にしない | debug log を出力しない |
| `VITE_BACKEND_URL` | Compose が `frontend-dev` に `http://backend:8080` を渡す | Vite proxy の Backend 接続先 | `http://localhost:8080`（`frontend/vite.config.ts`） |
| `CONTAINER_PREFIX` | Compose の変数置換だけで使う（コンテナには渡さない） | `frontend` と `backend` のコンテナの名前の前半（3.1 を参照） | `gotalk` |
| `FRONTEND_PORT` | Compose の変数置換だけで使う（コンテナには渡さない） | `frontend` の host 側のポート（3.1 を参照） | `5173` |
| `BACKEND_PORT` | Compose の変数置換だけで使う（コンテナには渡さない） | `backend` の host 側のポート（3.1 を参照） | `8080` |

「未設定時」の列は、アプリケーションが環境変数を受け取らなかったときの動作です。

`.env` を読むのは Docker Compose の変数置換だけで、Backend 自身は `.env` を読み込みません（`os.Getenv` で環境変数を読むだけです）。`OPENAI_VISION_MODEL`、`OPENAI_VISION_REASONING_EFFORT`、`DEBUG_TRANSLATION` は `docker-compose.yml` が backend に渡していないため、`.env` に書いても反映されず、Backend の既定値が使われます。これらはホスト上で Backend を直接実行する場合に、シェルの環境変数として渡したときだけ反映されます。（[development.md](development.md) を参照）

## 8. ネットワーク構成

```mermaid
flowchart LR
  Browser[Browser on host]

  subgraph Compose[Docker Compose default network]
    Frontend[frontend<br/>gotalk-frontend<br/>127.0.0.1:5173]
    Backend[backend<br/>gotalk-backend<br/>127.0.0.1:8080]
    BackendDev[backend-dev<br/>manual development commands]
  end

  OpenAI[OpenAI API]

  Browser -->|http://localhost:5173| Frontend
  Frontend -->|/api/<br/>http://backend:8080| Backend
  Browser -->|http://localhost:8080| Backend
  Backend -->|HTTPS| OpenAI
  BackendDev -.->|shares Compose network<br/>mounted backend source| Backend
```

`frontend` と `backend` は Compose default network 上で service 名により接続します。`frontend` から見た Backend の URL は `http://backend:8080` です。

図のコンテナの名前とポートは、`CONTAINER_PREFIX`、`FRONTEND_PORT`、`BACKEND_PORT` を指定しないとき（既定）の値です。

`ports` は `127.0.0.1` だけに公開しているため、host からは `frontend` が `localhost:5173`（`127.0.0.1:5173`）、`backend` が `localhost:8080`（`127.0.0.1:8080`）で到達できます。host の LAN 側のアドレスなど、host の外からは到達できません（前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。`backend` は OpenAI API へ outbound 接続します。

macOS などで `localhost` が IPv6 の `::1` に先に解決される環境でも、curl やブラウザは `::1` への接続に失敗した後に `127.0.0.1` へ接続し直すため、`http://localhost:5173` と `http://localhost:8080` はこれまでどおり使えます。`http://[::1]:8080` のように IPv6 のアドレスを直接指定した場合は接続できません。`localhost` を IPv4 にフォールバックしないツールでは、`127.0.0.1` を指定してください。

本番の VPS では、host 上の nginx が HTTPS を終端し、`127.0.0.1:5173` と `127.0.0.1:8080` に転送します。外からは HTTPS の nginx 経由でだけ GoTalk に届きます（前提は [infrastructure.md の「ポートの公開範囲の前提」](infrastructure.md#ポートの公開範囲の前提) を参照）。

`backend-dev` は同じ Compose project の service ですが、port は公開していません。`dev` profile に属しているため、サービス名を指定しない `docker compose up` では container が作られず、`docker compose run` で実行したときに作られます。Backend source を mount した開発用 container として使います。

## 9. 開発手順

Docker 開発環境の基本的な流れは次のとおりです。

1. 必要な環境変数を shell または `.env` から Compose に渡す
2. `docker compose build` で image を build する
3. `docker compose up frontend backend` で `frontend` と `backend` を起動する
4. `http://localhost:5173` で Frontend を確認する
5. `http://localhost:8080/health` で Backend の health check を確認する
6. Backend 開発用 command は `docker compose run --rm backend-dev ...` で実行する

`backend-dev` は `profiles: ["dev"]` に属しているため、手順2と手順3のどちらでも build・起動の対象になりません。サービス名を指定しない `docker compose up` でも、起動するのは `frontend` と `backend` だけです。手順6の `docker compose run --rm backend-dev ...` は `--profile` を付けずに実行できます。

詳細な開発手順は [development.md](development.md) を参照してください。

## 10. 関連ドキュメント

- [architecture.md](architecture.md)
- [api.md](api.md)
- [development.md](development.md)
