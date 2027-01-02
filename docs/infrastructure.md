# Infrastructure

## 1. 概要

GoTalk は VPS 上で Docker Compose により `frontend` と `backend` を起動します。反映は GitHub Actions の CD workflow を手動で起動して行います（[ci-cd.md の「3. CD」](ci-cd.md#3-cd)）。

Backend は OpenAI API キーをサーバー側で扱い、OpenAI Audio Transcriptions API、OpenAI Responses API、OpenAI Realtime API へ outbound 接続します。Frontend は Backend の `/api` にリクエストし、Backend が文字起こし、翻訳、バックトランスレーション、TTS を実行します。

## 2. サーバー構成

VPS には repository の clone を置きません。反映に使うフォルダは [ci-cd.md の「サーバーのフォルダ」](ci-cd.md#サーバーのフォルダ) を参照してください。

Docker Compose の主な service は次のとおりです。

| Service | Container | Port | 役割 |
| --- | --- | --- | --- |
| `frontend` | `gotalk-production-frontend` | `127.0.0.1:5173:5173` | ビルドしたファイルを配る nginx |
| `backend` | `gotalk-production-backend` | `127.0.0.1:8080:8080` | Go API server |

コンテナの名前とポートは、`docker-compose.yml` では `CONTAINER_PREFIX`、`FRONTEND_PORT`、`BACKEND_PORT` の変数になっています。上の表は本番の値で、CD が渡します（[docker.md の「3.1 コンテナの名前、ポート、自動起動」](docker.md#31-コンテナの名前ポート自動起動) を参照）。

`frontend` と `backend` には `restart: unless-stopped` を設定しています。VPS の再起動の後に Docker が起動すると、`frontend` と `backend` も自動で起動します。`docker compose stop` などで止めたコンテナは自動では起動しません。

`frontend` と `backend` の `ports` は、VPS の IPv4 の loopback アドレス（`127.0.0.1`）だけに公開しています。すべての IPv4 のアドレス（`0.0.0.0`）にも、IPv6 のアドレス（`[::]` を含む）にも公開しません。そのため、VPS の外から `5173` と `8080` には直接接続できない構成です。ただし、これには Docker Engine のバージョンの前提があります（3 章の「ポートの公開範囲の前提」を参照）。

`docker-compose.yml` には `backend-dev` も定義されていますが、これは Backend 開発用 container です。通常運用で公開 port を持つ service ではありません。`backend-dev` には `profiles: ["dev"]` が付いているため、サービス名を指定しない `docker compose up` では起動しません。

## 3. ネットワーク構成

公開環境では HTTPS で GoTalk にアクセスできる状態です。ドメインと HTTPS の終端設定は repository の `docker-compose.yml` には含まれていません。HTTPS は VPS 上の nginx が終端します。nginx の設定は `deploy/server/nginx/` にあり、組み立てのときに VPS の `/etc/nginx` に置きます（[server-setup.md](server-setup.md)）。

本番の転送先は次のとおりです。

| nginx の location | 転送先 |
| --- | --- |
| `/` | `http://127.0.0.1:5173`（`frontend`） |
| `/api/` | `http://127.0.0.1:8080`（`backend`） |

`X-Real-IP` と `X-Forwarded-For` は、外から来た値を捨て、nginx につないできた相手のアドレスに付け直します。ステージングのドメインは、合言葉と期限付きの印ができるまで 403 を返します。

nginx の転送先は `127.0.0.1` で、Docker Compose の `ports` も `127.0.0.1` だけに公開しています。そのため、外からは HTTPS の nginx 経由でだけ GoTalk に届き、`5173` と `8080` に直接は届かない構成です（下の「ポートの公開範囲の前提」の条件を満たす場合）。

```mermaid
flowchart LR
  User[User Browser] -->|HTTPS / domain| Nginx[nginx<br/>HTTPS 終端]
  Internet[Internet] -.->|:5173 / :8080 直接は届かない<br/>Docker Engine 28.3.3 以上が前提| VPSHost[VPS の外向きアドレス]
  Nginx -->|/ → http://127.0.0.1:5173| Frontend[frontend<br/>gotalk-production-frontend<br/>127.0.0.1:5173]
  Nginx -->|/api/ → http://127.0.0.1:8080/api/| Backend[backend<br/>gotalk-production-backend<br/>127.0.0.1:8080]
  Frontend -->|/api proxy<br/>http://backend:8080| Backend
  Backend -->|HTTPS| OpenAI[OpenAI API<br/>Responses API / Audio Transcriptions API / Realtime API]

  subgraph VPS[VPS]
    Nginx
    VPSHost
    subgraph Compose[Docker Compose]
      Frontend
      Backend
    end
  end
```

Compose 内では `frontend` と `backend` が default network 上で service 名により接続します。`frontend` の nginx は `/api/` を `http://backend:8080` に転送します（本番では、VPS の nginx が `/api/` を直接 `backend` に送ります）。

Backend は OpenAI API へ HTTPS で outbound 接続します。

### レート制限と timeout

OpenAI の利用料を守るためのレート制限の設計は [rate-limit-design.md](rate-limit-design.md) にあります。1回あたりの費用の上限、キャンセルの伝播、回数の制限、1日と1か月の枠、IP ごとの制限が入っています。入力の上限とエラーの応答は [api.md](api.md) の「3. 共通仕様」を参照してください。

`/api/interpret` と `/api/photo` の timeout は、Backend、nginx、Frontend の3層を `Backend < nginx < Frontend` の順に長くしています（[rate-limit-design.md](rate-limit-design.md) の 5.11）。

| 層 | `/api/interpret` | `/api/photo` | `/api/translate` | `/api/tts` |
| --- | --- | --- | --- | --- |
| Backend の処理の deadline | 55 秒 | 55 秒 | 25 秒 | 25 秒 |
| nginx の `proxy_read_timeout` | 60 秒 | 60 秒 | 60 秒 | 60 秒 |
| Frontend の timeout | 65 秒 | 65 秒 | 30 秒 | 30 秒 |

Backend の deadline を 60 秒より長くする場合は、`deploy/server/nginx/proxy.conf` の `proxy_read_timeout` も合わせて変える必要があります。nginx の `client_max_body_size` は、`/api/interpret` が 3 MiB、ほかの `/api/` が 2 MiB です。Backend の上限（`/api/interpret` は 2 MiB、写真は 1 MiB）より大きくして、Backend が先に断るようにしています。

Backend は CORS のヘッダを付けません。本番は nginx、開発環境は Vite の proxy を通るので、ブラウザから見て Frontend と API は同じオリジンです。

Backend は `SIGTERM` を受けると、処理中のリクエストを最大 25 秒待ってから終了します（graceful shutdown）。`docker-compose.yml` の `backend` には、これより長い `stop_grace_period: 30s` を設定しています。

### ポートの公開範囲の前提

[server-setup.md](server-setup.md) で組み立てたサーバーでは、Docker を root でない形で動かすので、公開したポートの通信も ufw の規則を通ります。`127.0.0.1` の指定と ufw の両方で塞ぎます。以下は、root で動く Docker を使う場合の前提です。

`5173` と `8080` に外から直接届かないことは、次の 2 点を前提にしています。

| 前提 | 内容 |
| --- | --- |
| Docker Engine が 28.3.3 以上であること | Docker のドキュメント（Port publishing and mapping）には、28.0.0 より前のリリースでは、同じ L2 のセグメントにあるホスト（同じネットワークスイッチにつながったホストなど）から、localhost に公開したポートに届く、という警告があります（[moby/moby#45610](https://github.com/moby/moby/issues/45610)）。VPS では、VPS の事業者のネットワーク上の他のホストがこれに当たる可能性があります。この問題は 28.0.0 で修正されました（Docker Engine 28 のリリースノートの 28.0.0「Fix a security issue that was allowing neighbor hosts to connect to ports mapped on a loopback address.」、[moby/moby#49325](https://github.com/moby/moby/pull/49325)）。これとは別に、firewalld を使っているホストでは、28.2.0 から 28.3.2 のバージョンで firewalld を reload した後に、Docker が作る「host のインターフェースに届いたパケットがコンテナのアドレスに届かないようにする規則」が作り直されません。その結果、Docker のブリッジネットワークへの経路を設定した他のホストから、コンテナのアドレス経由で、loopback だけに公開したポートにも届くようになります（[GHSA-x4rx-4gw3-53p4](https://github.com/moby/moby/security/advisories/GHSA-x4rx-4gw3-53p4)、[CVE-2025-54388](https://cve.mitre.org/cgi-bin/cvename.cgi?name=CVE-2025-54388)、[moby/moby#50506](https://github.com/moby/moby/pull/50506)）。advisory によると、28.2.0 より前のリリースは影響を受けず、28.3.3 で修正されています。Rootless mode や Docker Desktop のように、Docker Engine が host の network namespace で動いていない場合も影響を受けません。advisory には、28.3.3 に更新できない場合の回避策として、「firewalld を reload した後に、次のいずれかを行う」という形で、docker daemon を再起動する、ブリッジネットワークを作り直す、Rootless mode を使う、の 3 つが書かれています（3 つとも「firewalld を reload した後に」の下に並んでいます）。VPS で firewalld を使っているかどうかはリポジトリからは確認できないため、28.3.3 以上を前提にしています。28.3.3 より前のバージョンの場合は、Docker Engine を更新するか、ホストの firewall で `5173` と `8080` への外からのアクセスを塞ぐ必要があります。firewall の backend が iptables（既定）の場合は、Docker の `DOCKER-USER` チェーンに規則を加えます。nftables の場合は、Docker の nftables の実装には `DOCKER-USER` チェーンがないため、独自の table と chain で対策します（Docker のドキュメント「[Docker with nftables](https://docs.docker.com/engine/network/firewall-nftables/)」の「Migrating `DOCKER-USER`」を参照） |
| `docker-compose.yml` の `ports` に `127.0.0.1` を指定していること | 外からのアクセスを塞いでいるのは、この `127.0.0.1` の指定です。ufw ではありません（次の段落） |

VPS の Docker Engine の現在のバージョン、firewall の backend（iptables か nftables か）、firewalld を使っているかどうかは、リポジトリからは確認できません。この前提の確認は、VPS で `docker version` を実行し、Server（Engine）のバージョンが 28.3.3 以上であることで行います。

補助的な確認として、28.0.0 で入った moby/moby#45610 への対策の規則（`127.0.0.1` 宛てで `lo` 以外から来た通信を落とす規則）が VPS にあることも、次のコマンドで確認できます。ただし、この規則は `127.0.0.1` 宛ての通信だけを対象にしており、CVE-2025-54388 で作り直されなかったコンテナのアドレス宛ての規則とは別のものです。そのため、この規則の有無では CVE-2025-54388 への対策は確認できず、バージョンの確認の代わりにはなりません。28.2.0 から 28.3.2 で firewalld を使っている場合は、確認したときに規則があっても、firewalld を reload した後の状態までは保証されません。なお、nftables の backend は Docker 29.0.0 から入った機能（Docker のドキュメント「Docker with nftables」では experimental）なので、CVE-2025-54388 の影響を受けるバージョン（28.2.0 から 28.3.2）は、いずれも iptables の backend です。下の表の nftables の行は、29.0.0 以上で nftables の backend を使っている場合の、moby/moby#45610 への対策の規則の確認です。

| firewall の backend | 確認のコマンド | 期待する結果 |
| --- | --- | --- |
| iptables | `sudo iptables -t raw -S PREROUTING \| grep 127.0.0.1` | `5173` と `8080` について、`-d 127.0.0.1/32 ! -i lo ... -j DROP` の規則がある |
| nftables | `sudo nft list table ip docker-bridges \| grep 'DROP REMOTE LOOPBACK'` | `5173` と `8080` について、`iifname != "lo" ip daddr 127.0.0.1 ... drop` の規則がある |

Docker のドキュメント（Packet filtering and firewalls の「Docker and ufw」）にあるとおり、Docker が公開したポートへの通信は `nat` テーブルで転送されます。そのため、ufw が使う `INPUT` と `OUTPUT` のチェーンに届く前に処理され、ufw の規則は効きません。以前、外から `5173` と `8080` に直接届いていたのも、`ports` が `0.0.0.0` と `[::]` に公開していたためで、ufw の設定にかかわらず届いていたと考えられます。VPS の ufw の現在の設定は、リポジトリからは確認できません。`ports` を変更するときは、ufw で塞いでいるつもりでも外に公開されることがあるため、`127.0.0.1` の指定を外さないよう注意してください。

## 4. デプロイ構成

本番もステージングも、手動で起動した CD だけが反映します。イメージは GitHub Actions で build し、VPS では build しません。流れ、サーバーのフォルダ、鍵の置き場所は [ci-cd.md の「3. CD」](ci-cd.md#3-cd) を参照してください。

VPS の上で `git pull` や `docker compose build` をしないでください。CD の照合を通らないものが本番で動きます。

## 5. 環境変数

現在利用している環境変数は次のとおりです。

| 環境変数 | 設定箇所 | 用途 | 未設定時 |
| --- | --- | --- | --- |
| `OPENAI_API_KEY` | Compose が `backend`、`backend-dev` に `${OPENAI_API_KEY}` を渡す | Backend から OpenAI API を呼び出すための API key | `/api/tts`、`/api/interpret` は HTTP 500 `service unavailable`、`/api/translate` は HTTP 500 `translation service unavailable` を返す |
| `APP_ENV`、`STAGING_PASSWORD` | `docker-compose.staging.yml` が `backend` に渡す | ステージングの合言葉（[server-setup.md](server-setup.md) の 5 章） | 本番として動き、合言葉を求めない |
| `OPENAI_MODEL` | Compose が `backend`、`backend-dev` に `${OPENAI_MODEL:-gpt-6-luna}` を渡す | 翻訳とバックトランスレーションに使う model | `gpt-6-luna` |
| `OPENAI_TRANSCRIBE_MODEL` | Compose が `backend` に渡す | `/api/interpret` の文字起こしと言語判定に使う model | `gpt-transcribe` |
| `TTS_PROVIDER` | Compose が `backend` に渡す | 読み上げの提供元（今は `openai` だけ） | `openai` |
| `OPENAI_TTS_MODEL` | Compose が `backend` に渡す | 読み上げの model（Realtime API で使えるもの） | `gpt-realtime-2.1-mini` |
| `OPENAI_TTS_VOICE` | Compose が `backend` に渡す | 読み上げの voice | `marin` |
| `DAILY_QUOTA_UNITS`、`RATE_LIMIT_PER_MINUTE`、`RATE_LIMIT_BURST`、`MAX_CONCURRENT_REQUESTS`、`MONTHLY_QUOTA_UNITS` | Compose が `backend` に渡す | 回数の制限（[rate-limit-design.md](rate-limit-design.md) の「10. 実装で決めた値」） | 同左の既定値 |
| `TRUST_PROXY_IP_HEADER`、`TRUSTED_PROXY_CIDRS`、`IP_RATE_LIMIT_*` | Compose が `backend` に渡す | IP ごとの制限。サーバーでは `deploy/compose.release.yml` が有効にし、`.env` では外せない | 無効 |
| `QUOTA_FILE` | Compose が `backend` に `/data/quota.json`（volume `gotalk-quota`）、`backend-dev` に `/tmp/quota.json` を渡す | 1日と1か月の枠の使用量を保存するファイル。書けないと、OpenAI を使う API は 503 になる | `/data/quota.json` |
| `DEBUG_TRANSLATION` | Compose では渡さない（`backend`、`backend-dev` とも） | 翻訳 debug log の出力制御。`true` のときだけ出力する。debug log は発話の内容を含むため、本番では有効にしない | debug log を出力しない |
| `VITE_BACKEND_URL` | Compose が `frontend-dev` に `http://backend:8080` を渡す | Vite proxy の Backend 接続先 | `http://localhost:8080`（`frontend/vite.config.ts`） |
| `OPENAI_VISION_MODEL` | Compose では渡さない。ホスト上で Backend を直接実行するときのシェルの環境変数だけ | `/api/photo`（写真の翻訳）で写真の文字を読み取って訳す model | `gpt-6-luna` |
| `OPENAI_VISION_REASONING_EFFORT` | Compose では渡さない。ホスト上で Backend を直接実行するときのシェルの環境変数だけ | `/api/photo` の推論の度合い（Responses API の `reasoning.effort`） | `none` |

「未設定時」の列は、アプリケーションが環境変数を受け取らなかったときの動作です。

VPS 側の `.env` には少なくとも `OPENAI_API_KEY` を設定します。`OPENAI_MODEL` は `docker-compose.yml` で default が定義されています。`CONTAINER_PREFIX`、`FRONTEND_PORT`、`BACKEND_PORT` は、本番でもステージングでも CD が渡すので、`.env` には書きません（[docker.md の「3.1 コンテナの名前、ポート、自動起動」](docker.md#31-コンテナの名前ポート自動起動) を参照）。

`.env` を読むのは Docker Compose の変数置換だけで、Backend 自身は `.env` を読み込みません（`os.Getenv` で環境変数を読むだけです）。`OPENAI_VISION_MODEL`、`OPENAI_VISION_REASONING_EFFORT`、`DEBUG_TRANSLATION` は `docker-compose.yml` が backend に渡していないため、`.env` に書いても反映されず、Backend の既定値が使われます。これらはホスト上で Backend を直接実行する場合に、シェルの環境変数として渡したときだけ反映されます。（[development.md](development.md) を参照）

```env
OPENAI_API_KEY=sk-...
OPENAI_MODEL=gpt-6-luna
```

`.env` の控えは取りません。入れ方は [server-setup.md の「3. OpenAI のキーを入れる」](server-setup.md#3-openai-のキーを入れる)、作り直しの考え方は [backup.md](backup.md) を参照してください。

## 6. ログ確認

手元では Docker Compose で、service の状態とログを確かめます。サーバーには clone がなく、Docker は利用者ごとに分かれているので、サーバーに入った画面で次の形で見ます（ステージングは `production` を `staging` に変えます）。

```bash
sudo -iu gotalk-production docker ps
sudo -iu gotalk-production docker logs gotalk-production-backend
```

手元での確かめ方は次のとおりです。

Service 状態:

```bash
docker compose ps
```

全 service のログ:

```bash
docker compose logs -f
```

Backend のログ:

```bash
docker compose logs -f backend
```

Frontend のログ:

```bash
docker compose logs -f frontend
```

### Backend のログに出力する情報

Backend のログには、利用者の発話の内容を出力しません。障害の調査に必要な、内容を含まない情報だけを出力します。

| 出力するもの | 例 |
| --- | --- |
| 処理の種類と結果 | `translate result: ja -> en`、`interpret result: en -> ja` |
| 言語 | 選択言語、翻訳元と翻訳先、文字起こしで判定した言語。対応言語の ID（`backend/languages.go` の `supportedLanguages`。`frontend/src/languages.ts` と同じ）と `unknown` 以外は `other` と出力し、文字起こしで判定した言語は、言語コード（`ja` など）の許可リスト（`backend/langcodes.go`。openai/whisper の `whisper/tokenizer.py` の `LANGUAGES` から作成）にない値を `other` と出力する |
| テキストの長さ | 文字起こしや翻訳の対象のテキストの文字数（rune の数）。例：`translate: text runes=7 lang0=ja lang1=en` |
| リクエストの概要 | `speaker`（選択言語のどちらかに一致する場合だけその言語、それ以外は `invalid`）、音声の長さ（ミリ秒）、`transcript` の有無 |
| 制限とキャンセル | 入力の上限を超えた、クライアントが切断した、処理の deadline に達した、OpenAI のエラーを変換した場合に、`endpoint`、`limit_type`（`input_size`、`canceled`、`timeout`、`service_unavailable`、`upstream_busy`、`global_rate`、`busy`、`daily`、`monthly`、`quota_state_error`、`ip_rate`、`ip_hourly`、`ip_overflow`、`untrusted_proxy`）、返した status（応答を書かない `canceled` は `none`）を出力する。例：`limit: endpoint=/api/translate limit_type=input_size status=400` |
| エラーの種類 | OpenAI API の HTTP status、エラー応答の `error.type` と `error.code`（英小文字、数字、`_` だけの 64 文字以下の値の場合だけ。null や欠落は `none`、それ以外は `invalid`）、エラー応答の本文のバイト数（エラー応答の本文は 64 KiB までしか読まず、それを超える場合は `body over 65536 bytes (truncated)`、読み取りが途中で失敗した場合は `body read error after N bytes (<原因>)` と出力する。原因は、接続が途中で切れた場合は `unexpected EOF`、タイムアウトの場合は `timeout`、それ以外はエラーの型。失敗する前に完全なエラーの JSON を受け取れていた場合は、`type=server_error code=none, body read error after 64 bytes (unexpected EOF)` のように `type` と `code` も添える）、JSON のデコードエラーの種類と位置（`EOF` と `unexpected EOF` を区別する）、固有名詞保護の検証エラーの種類。例：`OpenAI error: OpenAI API returned status 429 (type=insufficient_quota code=insufficient_quota, body 312 bytes)` |

出力しないものは次のとおりです。

- 文字起こしのテキスト、翻訳の対象と結果、バックトランスレーション、固有名詞、プレースホルダの対応、翻訳 prompt
- OpenAI API の応答の本文（エラー応答の `error.message` を含む。エラー応答からは `error.type` と `error.code` だけを、上の条件を満たす場合に出力します）
- クライアントから送られる任意の文字列（`speaker` の任意の値、音声のファイル名、選択肢にない言語 ID）
- クライアントの IP アドレス

`DEBUG_TRANSLATION=true` の場合だけ、Backend は翻訳処理の debug log（`[DEBUG_TRANSLATION]` で始まる行）を出力します。debug log には、受信したテキスト、翻訳 prompt、OpenAI の応答、固有名詞の保護マップなど、発話の内容がそのまま含まれます。`docker-compose.yml` では `DEBUG_TRANSLATION` を渡していないため、本番では debug log は出力されません。本番では有効にしないでください。ローカルで調査に使う方法は [development.md](development.md) の「Backend の debug log」を参照してください。

## 7. 関連ドキュメント

- [architecture.md](architecture.md)
- [docker.md](docker.md)
- [ci-cd.md](ci-cd.md)
- [server-setup.md](server-setup.md)
- [backup.md](backup.md)
- [rate-limit-design.md](rate-limit-design.md)
