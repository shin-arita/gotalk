#!/usr/bin/env bash
# サーバーの nginx の設定を、本物の nginx（コンテナ）で動かして確かめる。docker が要る。外にはつながない
set -uo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
image="${NGINX_IMAGE:-nginx:1.28-alpine}"
work=$(mktemp -d)
name="gotalk-nginx-test-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1; rm -rf "$work"' EXIT
chmod 755 "$work"

mkdir -p "$work/conf.d" "$work/acme/.well-known/acme-challenge"
echo token >"$work/acme/.well-known/acme-challenge/x"
# shellcheck source=deploy/server/setup.sh
. "$root/deploy/server/setup.sh"
set +Eeu
PRODUCTION_DOMAIN=app.example.com STAGING_DOMAIN=staging.example.com PAGES_DOMAIN=pages.example.com
mkdir -p "$work/pages/sub"
echo top >"$work/pages/index.html"; echo policy >"$work/pages/policy.html"; echo sub >"$work/pages/sub/index.html"
for file in http https pages; do render "nginx/$file.conf" >"$work/conf.d/gotalk-$file.conf"; done
cp "$root/deploy/test/nginx/upstream.conf" "$work/conf.d/"
for domain in "$PRODUCTION_DOMAIN" "$STAGING_DOMAIN" "$PAGES_DOMAIN"; do
  mkdir -p "$work/live/$domain"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=$domain" \
    -keyout "$work/live/$domain/privkey.pem" -out "$work/live/$domain/fullchain.pem" 2>/dev/null
done
chmod -R a+rX "$work"

docker run -d --name "$name" -v "$work/conf.d:/etc/nginx/conf.d:ro" -v "$root/deploy/server/nginx/tls.conf:/etc/nginx/snippets/gotalk-tls.conf:ro" \
  -v "$root/deploy/server/nginx/proxy.conf:/etc/nginx/snippets/gotalk-proxy.conf:ro" \
  -v "$work/live:/etc/letsencrypt/live:ro" \
  -v "$work/pages:/var/www/gotalk-pages:ro" \
  -v "$work/acme:/var/www/gotalk-acme:ro" "$image" >/dev/null || exit 1
failed=0
# 右側は「*」を使える形で比べる
# shellcheck disable=SC2053
expect() { if [[ "$2" = $3 ]]; then echo "OK $1"; else echo "NG $1: $2"; failed=1; fi; }

sleep 1
docker logs "$name" 2>&1 | grep -E "emerg|warn"
syntax=$(docker exec "$name" nginx -t 2>&1)
expect "文法の検査が通る" "$syntax" "*test is successful*"
expect "警告がない" "$(grep -c warn <<<"$syntax")" 0
ip=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name")
gateway=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' "$name")
get() {
  local host="$1" path="$2"; shift 2
  curl -sk --noproxy "$host" -m 20 --resolve "$host:443:$ip" --resolve "$host:80:$ip" "$@" "https://$host$path"
}
app="$PRODUCTION_DOMAIN"
fake=(-H 'X-Real-IP: 203.0.113.9' -H 'X-Real-IP: 203.0.113.10' -H 'X-Forwarded-For: 203.0.113.9')

expect "画面に届く" "$(get "$app" /)" "frontend *"
for path in / /api/translate /api/interpret; do
  expect "$path: 外から来た X-Real-IP を捨てて付け直す" "$(get "$app" "$path" "${fake[@]}")" "* real=\[$gateway\] forwarded=\[$gateway\] *"
done
expect "/api/ の道の名前を変えない" "$(get "$app" '/api/tts?a=1')" "backend *uri=\[/api/tts?a=1\]*"

code() { get "$@" -o /dev/null -w '%{http_code}'; }
truncate -s 2621440 "$work/2.5m"; truncate -s 3145729 "$work/3m1"; truncate -s 2097153 "$work/2m1"
expect "/api/interpret: 2.5 MiB は nginx を通る" "$(code "$app" /api/interpret --data-binary "@$work/2.5m")" 200
expect "/api/interpret: 3 MiB を超えると nginx が断る" "$(code "$app" /api/interpret --data-binary "@$work/3m1")" 413
expect "ほかの /api/: 2 MiB を超えると nginx が断る" "$(code "$app" /api/photo --data-binary "@$work/2m1")" 413

staging="$STAGING_DOMAIN"
headers() { get "$staging" "$@" -o /dev/null -D - | tr -d '\r'; }
for path in / /assets/a.js /staging/session; do
  expect "ステージング: 合言葉なしでは見せない: $path" "$(headers "$path")" "HTTP/* 401*WWW-Authenticate: Basic *"
done
expect "ステージング: 断ったときは印を渡さない" "$(headers / | grep -ci '^set-cookie')" 0
expect "ステージング: 違う合言葉では見せない" "$(code "$staging" / -u u:x)" 401
expect "ステージング: 合言葉で見える" "$(get "$staging" / -u u:p "${fake[@]}")" "staging-frontend real=\[$gateway\]"
expect "ステージング: 合言葉で印を渡す" "$(headers / -u u:p | grep -i '^set-cookie')" "Set-Cookie: __Host-gotalk_staging=ok; Path=/; Secure; HttpOnly"
expect "ステージング: HTTPS だけの決まりも付く" "$(headers / -u u:p | grep -ci '^strict-transport')" 1
expect "ステージング: 画面を共有の控えに残させない" "$(headers / -u u:p | grep -i '^cache-control')" "Cache-Control: private, no-cache"
expect "ステージング: POST でも確かめる" "$(code "$staging" / -d x)" 401
expect "ステージング: 印だけで見える" "$(code "$staging" / -H 'Cookie: __Host-gotalk_staging=ok')" 200
expect "ステージング: 確かめの道は外から開けない" "$(code "$staging" /_staging_session -u u:p)" 404
expect "ステージング: /api/ は印を付けたまま Backend に渡す" \
  "$(get "$staging" /api/translate -H 'Cookie: __Host-gotalk_staging=ok' "${fake[@]}")" "staging-backend real=\[$gateway\] cookie=\[__Host-gotalk_staging=ok\] uri=\[/api/translate\]"
expect "ステージング: /health は外に出さない" "$(code "$staging" /health)" 401
expect "ステージング: 3 MiB を超えると nginx が断る" "$(code "$staging" /api/interpret --data-binary "@$work/3m1")" 413
for page in "/ top" "/index.html top" "/policy.html policy" "/policy policy" "/sub/ sub"; do
  expect "動かないページ: ${page% *}" "$(get "$PAGES_DOMAIN" "${page% *}")" "${page#* }"
done
expect "動かないページ: 無いものは 404" "$(code "$PAGES_DOMAIN" /api/translate)" 404
expect "動かないページ: 読むだけ" "$(code "$PAGES_DOMAIN" / -d x)" 403
expect "動かないページ: スクリプトを動かさない" "$(get "$PAGES_DOMAIN" / -o /dev/null -D - | grep -ci "^content-security-policy: default-src 'none'")" 1
# 公開しない種類のファイルがあれば、組み立てを始める前に止まる
pages_ok() { (check_pages "$work/pages") >/dev/null 2>&1 && echo yes || echo no; }
expect "pages/: 決まった種類だけなら通す" "$(pages_ok)" yes
for odd in .env x.js "a b.html" sub/x.html.bak; do
  touch "$work/pages/$odd"; expect "pages/: $odd があれば止める" "$(pages_ok)" no; rm "$work/pages/$odd"
done
ln -s /etc/hostname "$work/pages/link.html"; expect "pages/: リンクがあれば止める" "$(pages_ok)" no
expect "知らない名前は切る" "$(code other.example.com /; :)" 000
plain() { curl -s --noproxy "$ip" -m 10 -H "Host: $1" "http://$ip$2" "${@:3}"; }
expect "HTTP は HTTPS に送る" "$(plain "$app" '/a?b' -o /dev/null -w '%{http_code} %{redirect_url}')" "301 https://$app/a?b"
expect "証明書の確認には HTTP で答える" "$(plain "$app" /.well-known/acme-challenge/x)" token
expect "HTTP でも知らない名前は切る" "$(plain other.example.com / -o /dev/null -w '%{http_code}')" 000
exit "$failed"
