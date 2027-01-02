# CI/CD

## 1. 概要

GoTalk は GitHub Actions で CI、CD、Codex Review ラベル運用を行います。

現在存在する workflow は次の 4 つです。

- `.github/workflows/ci.yml`
- `.github/workflows/cd.yml`
- `.github/workflows/cd-staging.yml`
- `.github/workflows/codex-review-request.yml`

本番もステージングも、反映は手動で起動したときだけ始まります。`main` への merge や CI の成功では、何も反映しません。

```mermaid
flowchart LR
  PR[Pull Request] --> CI[CI]
  PR --> Codex[Codex Review]
  CI --> Merge[merge to main]
  Codex --> Merge
  Merge --> CIMain[CI<br/>push to main]
  CIMain -.->|手動で起動| STG[CD staging<br/>build を1回だけ行う]
  STG --> STGOK[ステージングで確かめる]
  STGOK -.->|手動で起動| CD[CD<br/>同じコミット・同じ bundle か照合]
  CD --> Approval[production Environment<br/>有田さんの許可]
  Approval --> VPS[もう一度照合して反映<br/>画面と /health を確かめる]
```

## 2. CI

CI は `.github/workflows/ci.yml` で定義されています。

Trigger:

- `push` to `main`
- `pull_request`

workflow 全体の `permissions` は `contents: read` です。各 job の `actions/checkout` には `persist-credentials: false` を指定しています。

### Frontend

Frontend job は `frontend` directory で実行されます。

| 項目 | 内容 |
| --- | --- |
| runner | `ubuntu-latest` |
| action | `actions/checkout@v7`、`actions/setup-node@v7` |
| Node.js | `22` |
| cache | `npm`、`frontend/package-lock.json` |
| install | `npm ci` |
| lint | `npm run lint` |
| test | `npm run test` |
| coverage | `npm run test:coverage` |
| build | `npm run build` |

### Backend

Backend job は `backend` directory で実行されます。

| 項目 | 内容 |
| --- | --- |
| runner | `ubuntu-latest` |
| action | `actions/checkout@v7`、`actions/setup-go@v7` |
| Go | `setup-go` の `go-version: "1.27"` と `check-latest: true`（1.27 系の最新パッチ） |
| cache | `backend/go.sum` |
| gofmt | `gofmt -l .` の結果が空でなければ失敗 |
| vet | `go vet ./...` |
| test | `go test ./...` |
| build | `go build -o /tmp/gotalk-backend .` |

Go のバージョンは次のように決まります。

| 対象 | 指定 | 使われる Go |
| --- | --- | --- |
| CI | `setup-go` の `go-version: "1.27"` と `check-latest: true` | CI の実行時点での 1.27 系の最新パッチ |
| 本番の Docker build（CD） | `backend/Dockerfile` の `golang:1.27-alpine` | `deploy/cd/build-bundle.sh` が `docker build --pull` で pull した、build の時点で `golang:1.27-alpine` が指しているパッチ |
| `backend/go.mod` | `go 1.26.0` | 必要な最低バージョン。CI と Docker のどちらのパッチもこれを満たす |

CI は実行のたびに 1.27 系の最新パッチをセットアップします。反映に使うイメージは、CD (staging) が `docker build --pull` で base image の新しい版を pull してから build します。CI と build の時点が違う場合などは、CI と本番でパッチバージョンが異なることがあります。

開発用の `docker compose build` や `docker compose up --build` は `--pull` を付けないため、手元にある base image を使います。

### Deploy scripts

`bash deploy/test/run.sh` で、反映の仕組み（3 章）を確かめます。`docker`、`curl`、`gh`、`ssh` は `deploy/test/fake` の代わりを使うので、どこにもつながりません。`cd.yml` と `cd-staging.yml` が手動だけで始まることと、鍵を読む job が決まりどおりであることも確かめます。

続けて `bash deploy/test/nginx.sh` で、サーバーの nginx の設定を本物の nginx で確かめます（[server-setup.md の「6. テスト」](server-setup.md#6-テスト)）。

`ci.yml` の各 action（`actions/checkout@v7`、`actions/setup-node@v7`、`actions/setup-go@v7`）は、Node.js 24 で動くメジャーバージョンです。

`go vet` の前に gofmt の確認 step を実行します。`gofmt -l .` が整形されていないファイルを 1 件でも表示した場合は、そのファイル名を出力して job を失敗させます。

## 3. CD

### 流れ

1. `main` の push の CI が成功したコミットを1つ選び、`CD (staging)` を起動する
2. GitHub Actions がイメージを1回だけ build し、反映に要るものを1つのファイル（`bundle.tar`）にまとめて、artifact `gotalk-release` に置く（30 日で消える）。VPS では build しない
3. `staging` Environment を通り、ステージングに反映する。画面と `/health` を確かめる
4. 有田さんがステージングを確かめる
5. そのコミットと、3 の run の番号を渡して `CD` を起動する。ステージングで確かめた `bundle.tar` をそのまま使い、build し直さない
6. 有田さんが `production` Environment で許可すると、本番に反映する

起動は `main` から行います。GitHub の画面の「Run workflow」のほか、`gh api` でもできます。

```bash
gh api -X POST repos/shin-arita/gotalk/actions/workflows/cd-staging.yml/dispatches \
  -f ref=main -f 'inputs[sha]=<SHA>'
gh api -X POST repos/shin-arita/gotalk/actions/workflows/cd.yml/dispatches \
  -f ref=main -f 'inputs[sha]=<SHA>' -f 'inputs[staging_run_id]=<CD (staging) の run の番号>'
```

### 反映の前に確かめること

| いつ | 確かめること | 場所 |
| --- | --- | --- |
| 許可の前 | `main` から起動した。コミットが `main` にあり、`main` への push の CI が成功している | `deploy/cd/resolve.sh` |
| 許可の前（本番） | 渡された run が、このリポジトリの `main` から起動して成功した `CD (staging)` で、その bundle のコミットが指定と同じ。bundle の SHA-256 を記録する | `deploy/cd/resolve.sh` |
| 許可の後 | bundle をもう一度取り、SHA-256 が許可の前と同じ。許可の後に `main` が進んでも、許可されたものだけが出る | `deploy/cd/fetch-bundle.sh` |
| サーバーの上 | フォルダに見覚えのない変更がない。届いたものの SHA-256 とコミットが同じ | `deploy/cd/server-deploy.sh` |

どれか1つでも違えば、反映せずに CD が失敗します。

frontend のイメージに Node.js が入っている（開発用サーバーで動く）ときは、build で失敗し、ステージングにも出せません。

### 反映の後に確かめること

- 動いている2つのコンテナのイメージが、届いたものと同じ
- 画面が 200 を返し、`/health` が `{"status":"ok"}` を返す（続けて3回）

確かめが済むまで、コンテナの `restart` は `no` です。途中でサーバーが再起動しても、確かめていない版は上がりません。済んだら `unless-stopped` にします。

### 失敗したとき

| いつ失敗したか | 動き |
| --- | --- |
| 新しい版を起動する前 | 公開中の版に触れない |
| 起動した後 | 起動した版を止め、公開を止める。前の版を自動では出さない |
| 接続が切れた、処理が落ちた | 次の step の `stop-unverified` か、次の反映の始めに、確かめの途中の版を止める |

本番の失敗は、有田さんに割り当てた Issue で知らせます。確かめ済みの前の版があれば、それを出すための値（コミットと run の番号）も書きます。出すときも、いつもどおり `CD` の照合と許可を通します。前の版の artifact が消えていれば、もう一度 `CD (staging)` から始めます。

公開中の版より前の版は、`rollback` を選んだときだけ出せます。古い許可を後から通して、知らないうちに前の版へ戻ることを防ぐためです。

### 同時に動かさない

本番とステージングの `deploy` job は、同じ `concurrency` の group（`gotalk-vps-deploy`、`queue: max`、`cancel-in-progress: false`）を使います。許可を待つ job が後ろの job を待たせることがあるので、許可するか断るかはすぐに決めます。サーバーの上でも、`~/.gotalk-deploy.lock` のロックを取ります。

### サーバーのフォルダ

| | 本番 | ステージング |
| --- | --- | --- |
| フォルダ | `~/gotalk-production` | `~/gotalk-staging` |
| Compose のプロジェクトとコンテナの名前の頭 | `gotalk-production` | `gotalk-staging` |
| ポート（`127.0.0.1` だけ） | `5173`、`8080` | `5174`、`8081` |

フォルダの中身は `.env`、`releases/`（確かめ済みの版を2つまで）、`state/`（記録）だけです。リポジトリの clone は置きません。

`state/inventory` に、全部のファイルの種類・権限・持ち主・SHA-256 を記録し、反映の前に比べます。`.env` の変更も見覚えのない変更として止まります。最初の用意のときと、`.env` を自分で変えたときは、サーバーの上で中身を見てから記録し直します。CD のログは公開されるので、CD では件数だけを出します。どのファイルかは `check` で見ます。

```bash
ssh <サーバー> bash -s check production < deploy/cd/server-deploy.sh    # 記録と違うファイルの名前を出す
ssh <サーバー> bash -s accept production < deploy/cd/server-deploy.sh   # 今の中身を記録する
```

反映の途中で処理が切れても記録と中身は食い違わず、次の反映は `accept` なしで始められます。この記録は、フォルダに書ける人が記録ごと書き換えた場合は見つけられません。

### GitHub の設定

`production` と `staging` の Environment に、それぞれ次を設定します。リポジトリのファイルからは、今の設定を確かめられません。CD を有効にする前に確かめます。

| 設定 | `production` | `staging` |
| --- | --- | --- |
| Required reviewers | `shin-arita` | `shin-arita` |
| Deployment branches | `main` だけ | `main` だけ |
| secrets | `PRODUCTION_SSH_HOST`、`PRODUCTION_SSH_USER`、`PRODUCTION_SSH_KEY`、`PRODUCTION_SSH_KNOWN_HOSTS` | `STAGING_SSH_HOST`、`STAGING_SSH_USER`、`STAGING_SSH_KEY`、`STAGING_SSH_KNOWN_HOSTS` |

- secrets は Environment にだけ置く。リポジトリ全体の secrets に置くと、ほかの workflow からも読める。前の `VPS_HOST`、`VPS_USER`、`VPS_SSH_KEY` は消す
- 名前を本番とステージングで分けているので、置き忘れたときに、もう一方の鍵が代わりに使われることはない
- `*_KNOWN_HOSTS` には、サーバーの公開鍵を `known_hosts` の形で入れる。合わないサーバーにはつながない

## 4. ステージング

ステージングは、本番と同じ VPS で、本番と並べて動かします。Frontend の音声に関わる変更を、本番に出す前に iPhone で確かめるための環境です。合言葉がないと、画面も `/api/` も使えません（[server-setup.md の「5. ステージングの合言葉」](server-setup.md#5-ステージングの合言葉)）。反映の流れは 3 章と同じで、`docker-compose.staging.yml`（`mem_limit` と合言葉）を重ねて起動します。

出せるのは `main` にあるコミットだけです。PR のコミットは出せません。

ステージングを作った直後に、iPhone の Safari と Chrome で、画面が開き、`/api` の呼び出しが通り、マイクの許可の前と後の両方で録音できることを確かめます。

## 5. GitHub Actions

現在存在する workflow は次のとおりです。

| ファイル名 | Trigger | 役割 |
| --- | --- | --- |
| `.github/workflows/ci.yml` | `push` to `main`、`pull_request` | Frontend の lint / test / coverage / build、Backend の gofmt / vet / test / build、反映の仕組みのテスト |
| `.github/workflows/cd.yml` | `workflow_dispatch`（入力は `sha`、`staging_run_id`、`rollback`） | ステージングで確かめたものを、`production` Environment の許可の後に本番へ反映 |
| `.github/workflows/cd-staging.yml` | `workflow_dispatch`（入力は `sha`） | `main` にあるコミットを build し、ステージングへ反映 |
| `.github/workflows/codex-review-request.yml` | `issue_comment` created、`pull_request` synchronize | `@codex review` request と Codex bot result に応じて PR label を更新 |

`codex-review-request.yml` は次の label を扱います。

| Label | 用途 |
| --- | --- |
| `review-pending` | Codex review 待ち |
| `merge-ready` | review 結果が merge 可能 |
| `merge-blocked` | review 結果が merge block |

`@codex review` を含む人間の PR comment では `review-pending` を追加し、`merge-ready` と `merge-blocked` を外します。Bot comment では本文の keyword から ready / blocked を判定し、`merge-ready` または `merge-blocked` を適用します。PR synchronize では `merge-ready` を外して `review-pending` を追加します。`merge-blocked` は synchronize では外しません。

## 6. 開発フロー

現在の運用フローは次のとおりです。

1. feature branch を作成する
2. Claude Code で実装、修正、テスト、ドキュメント更新を行う
3. commit する
4. branch を push する
5. Pull Request を作成する
6. GitHub Actions CI で Frontend / Backend の検証を行う
7. PR comment で `@codex review` を依頼する
8. Codex Review の結果に応じて `merge-ready` または `merge-blocked` label が付く
9. CI と review 結果を確認して merge する
10. `main` への push を trigger に CI が起動する
11. `CD (staging)` を手動で起動し、そのコミットをステージングに出す
12. 有田さんが iPhone でステージングを確かめる
13. `CD` を手動で起動し、有田さんが許可すると、確かめたものが本番に出る

## 7. 品質保証

品質保証は CI、テスト、build、Codex Review を組み合わせます。

Frontend:

- ESLint: `npm run lint`
- Vitest: `npm run test`
- coverage: `npm run test:coverage`
- TypeScript / Vite build: `npm run build`

Backend:

- Go vet: `go vet ./...`
- Go test: `go test ./...`
- Go build: `go build -o /tmp/gotalk-backend .`

Codex Review:

- PR 差分に対する review request を `@codex review` comment で開始する
- review request 中は `review-pending` を使う
- review 結果 comment に応じて `merge-ready` または `merge-blocked` を付ける
- PR 更新時は `merge-ready` を外し、再 review 待ちとして `review-pending` を付ける

## 8. デプロイ後確認

CD は、画面が 200 を返し、`/health` が `{"status":"ok"}` を返すまでを確かめます（3 章）。確かめられなければ CD は失敗になります。

## 9. 関連ドキュメント

- [development.md](development.md)
- [testing.md](testing.md)
- [architecture.md](architecture.md)
