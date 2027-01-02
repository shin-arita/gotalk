# サーバーの組み立て

初期化したばかりのサーバーを、リポジトリの `deploy/server/` だけで GoTalk のサーバーに組み立てる手順です。前のサーバーの設定、証明書、鍵、`.env`、スクリプトは1つも写しません。

## 1. できあがる形

| もの | 決まり |
| --- | --- |
| OS | サーバーの会社の標準の一覧から選べる、サポート中のいちばん新しい Ubuntu LTS |
| 外から届く口 | SSH（22）、80、443 だけ。ufw と、サーバーの会社のパケットフィルターの両方で絞る |
| SSH | 鍵だけ。パスワードと root では入れない。使える鍵は `/etc/ssh/gotalk-keys/` にあるものだけで、足せるのは root だけ（各自の `~/.ssh/authorized_keys` は読まない） |
| 安全の更新 | Ubuntu と Docker の更新を毎日自動で入れ、再起動が要るときは朝4時に再起動する |
| HTTPS | nginx。証明書は Let's Encrypt から新しく取り、自動で更新する |
| 見張り | Uptime Kuma。`127.0.0.1:3001` だけ |
| スワップ | 2GB。サーバーに1つもないときだけ作る |
| ほかの動かないページ | 要るときだけ。GoTalk と別のドメインで、置いた HTML をそのまま見せる |

本番・ステージング・見張りは、サーバーの利用者から分けます。

| 利用者 | 使うもの | 入り方 |
| --- | --- | --- |
| `gotalk-production` | `~/gotalk-production`、自分だけの Docker | 本番の反映用の鍵 |
| `gotalk-staging` | `~/gotalk-staging`、自分だけの Docker | ステージングの反映用の鍵 |
| `uptime-kuma` | 自分だけの Docker | 入れない |
| 人（`ADMIN_USER`） | sudo | 人の鍵 |

Docker は、利用者ごとに root でない形（rootless）で動かします。root で動く Docker は使いません。root の Docker を使える利用者は、サーバーのどのファイルにも触れるので、ステージングの鍵で本番に触れてしまうためです。

反映用の利用者は、サーバーの中から `127.0.0.1` の口には届きます。ステージングの鍵で本番のファイルやコンテナは変えられませんが、本番の API を呼ぶことはできます（1日の枠などの制限は同じようにかかります）。

## 2. 組み立てる

始める前に、次を用意します。

- 初期化が済んだサーバーと、サーバーの会社のパケットフィルターで SSH・80・443 だけを開けた状態
- 本番とステージングのドメインの向き先が、そのサーバーになっていること
- 新しく作った ed25519 の鍵を3組（人、本番の反映、ステージングの反映）。サーバーに渡すのは公開鍵だけ

1. 確かめた main のコミットの `deploy/` を、手元からサーバーに送ります。

   ```bash
   git archive <コミット> deploy | ssh <人の利用者>@<サーバー> 'mkdir gotalk-setup && tar -x -C gotalk-setup'
   ```

2. サーバーの上で `deploy/server/settings.example` を `~/settings` に写し、ドメインと公開鍵を書きます。このファイルはリポジトリに入れません。
   GoTalk とは別の動かないページも置くときは、`PAGES_DOMAIN` を書き、`~/pages/` に `index.html` などを置きます。置けるのは html・css・png・jpg・svg・ico・txt だけで、ほかの種類やリンクがあると、始める前に止まります。スクリプトは動きません。`/名前` でも `/名前.html` が開きます。中身を直すときは、`~/pages/` を直して 3 をもう一度実行します。
3. 組み立てます。途中で止まったら、出た理由を直して、同じ命令をもう一度実行します。

   ```bash
   cd ~/gotalk-setup && sudo bash deploy/server/setup.sh ~/settings
   ```

   画面に出しながら記録も残したいときに、`sudo … | tee` の形にしません。Ubuntu 26.04 の sudo では、途中の apt が一時停止したまま進まなくなりました。先に `sudo true` でパスワードを入れ、`sudo setsid --wait bash deploy/server/setup.sh ~/settings </dev/null >setup.log 2>&1` で動かします。

4. **今の接続を切らずに**、別の画面から人の鍵で入れることを確かめます。入れないときは、残してある接続か、サーバーの会社のコンソールで直します。
5. サーバーの外から、SSH・80・443 のほかの口に届かないことを確かめます。

今の状態は、いつでも次の命令で確かめられます。

```bash
sudo bash deploy/server/setup.sh --check
```

## 3. OpenAI のキーを入れる

本番とステージングで別のキーを使います。キーは画面にも命令の履歴にも残しません。

**次の命令は、手元の Mac ではなく、サーバーに入った画面で打ちます。** Mac の標準のシェル（zsh）では `read -rsp` が同じように動かず、貼ったキーが画面と命令の履歴に残ります。

- 打つ前に、行の頭がサーバーの利用者とサーバーの名前（`<人の利用者>@…`）になっていることを見ます
- 1行ずつ貼ります。まとめて貼ると、次の行がキーとして読まれることがあります
- `OpenAI のキー:` と出たときだけ、キーを貼って Enter を押します。文字が出ないのが正しい動きです。出なければ、キーを貼らずに止まります

`production` を `staging` に変えて、2回行います。

```bash
cd ~/gotalk-setup
sudo -v    # パスワードを先に済ませ、キーの入力と混ざらないようにする
e=production
id gotalk-$e >/dev/null && read -rsp 'OpenAI のキー: ' key; echo
printf 'OPENAI_API_KEY=%s\n' "$key" | sudo -u gotalk-$e sh -c "umask 077; cat > /home/gotalk-$e/gotalk-$e/.env"
unset key
sudo -iu gotalk-$e bash -s accept $e < deploy/cd/server-deploy.sh
```

最後の命令は、今のフォルダの中身を正しいものとして記録します（[ci-cd.md の「サーバーのフォルダ」](ci-cd.md#サーバーのフォルダ)）。`.env` を変えたら、もう一度実行します。

キーの命令は `.env` を丸ごと書き直します。ステージングのキーを入れ直したときは、5 章の合言葉ももう一度入れます。

このあとの GitHub の鍵の設定と反映は [ci-cd.md の「3. CD」](ci-cd.md#3-cd) のとおりです。接続先の利用者は `gotalk-production` と `gotalk-staging` です。

## 4. ふだんの操作

ステージングは確かめるときだけ動かします。Docker ごと止めると、メモリも空きます。サーバーの再起動の後は、止まったままになります。

```bash
sudo systemctl --user -M gotalk-staging@ stop docker     # 止める
sudo systemctl --user -M gotalk-staging@ start docker    # 動かす（反映の前にも要る）
sudo -iu gotalk-production docker ps                     # 本番のコンテナを見る
```

見張りの画面は、手元で次を実行してから `http://127.0.0.1:3001` を開きます。最初に開いたときに、管理用の合言葉を決めます。

```bash
ssh -N -L 3001:127.0.0.1:3001 <人の利用者>@<サーバー>
```

## 5. ステージングの合言葉

ステージングは、合言葉を知っている人だけが使えます。合言葉は、パスワード管理のアプリなどで作った **英字と数字だけの 20 文字以上** にし、ほかで使っているものを使いません。画面にも命令の履歴にも残さずに `.env` に足します。

**3 章と同じく、手元の Mac ではなく、サーバーに入った画面で、1行ずつ打ちます。** Mac で打つと、貼った合言葉が画面と命令の履歴に残ります。`ステージングの合言葉:` と出たときだけ貼ります。3 章のキーを先に入れておきます（後から入れると、合言葉が消えます）。

```bash
cd ~/gotalk-setup
sudo -v
id gotalk-staging >/dev/null && read -rsp 'ステージングの合言葉: ' p; echo
printf 'STAGING_PASSWORD=%s\n' "$p" | sudo -u gotalk-staging sh -c "cat >> /home/gotalk-staging/gotalk-staging/.env"
unset p
sudo -iu gotalk-staging bash -s accept staging < deploy/cd/server-deploy.sh
```

ステージングを開くと、ブラウザが名前と合言葉を聞きます。名前は何でもかまいません。

- 合言葉が合うと、Backend が 12 時間の期限が付いた印（Cookie）を渡します。iPhone の Safari は画面の中からの通信に合言葉を付けないことがあるので、`/api/` は合言葉ではなく印で確かめます
- `/api/` は、Backend が毎回、印の署名と期限を確かめます。印がない・偽物・期限切れ・ほかの環境のものは 403 で断り、OpenAI は呼びません
- 期限が切れたら、画面を読み込み直すと新しい印を受け取ります
- 合言葉を変えるときは、`.env` の `STAGING_PASSWORD` の行を書き換え、上の最後の命令で変更を記録し、そのあと `CD (staging)` で反映し直します。最後の命令だけでは動いている Backend は変わらず、前の合言葉と印が使えるままです。反映し直すと、前の印は全部使えなくなります
- 本番には、合言葉も印もありません

## 6. テスト

`deploy/test/nginx.sh` が、nginx の設定を本物の nginx で動かし、文法、`X-Real-IP` の付け直し、大きさの上限、ステージングの合言葉、動かないページを確かめます。Docker が要ります。CI でも動きます。
