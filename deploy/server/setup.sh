#!/usr/bin/env bash
# 初期化したばかりの Ubuntu LTS を、GoTalk のサーバーに組み立てる。何度実行してもよい。
#   sudo bash deploy/server/setup.sh <設定のファイル>   組み立てて、最後に確かめる
#   sudo bash deploy/server/setup.sh --check             今の状態を確かめるだけ
# 手順は docs/server-setup.md。秘密の値は受け取らない。
set -Eeuo pipefail
umask 022
export LC_ALL=C DEBIAN_FRONTEND=noninteractive
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
keys=/etc/ssh/gotalk-keys

say() { echo "== $*"; }
fail() { echo "エラー: $*" >&2; exit 1; }

# 公開してよい種類のファイルだけか。隠しファイル、リンク、読めない名前のものがあれば止める
check_pages() {
  local odd
  [ ! -L "$1" ] || fail "pages/ がリンクです。本物のフォルダにしてください"
  [ -f "$1/index.html" ] || fail "設定のファイルの隣の pages/ に index.html がありません"
  odd=$(cd "$1" && find . -mindepth 1 -regextype posix-extended ! \( -type d -regex '(\./)?([A-Za-z0-9_-]+/?)+' \) \
    ! \( -type f -regex '\./([A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+\.(html|css|png|jpg|svg|ico|txt)' \) | head -3)
  [ -z "$odd" ] || fail "pages/ に、公開しない種類のファイルがあります: $odd"
}

load_settings() {
  local name value file="$1"
  [ -f "$file" ] || fail "設定のファイルがありません"
  # 中身を実行しないで、決まった名前だけを読む
  for name in PRODUCTION_DOMAIN STAGING_DOMAIN ADMIN_USER ADMIN_PUBLIC_KEY PRODUCTION_PUBLIC_KEY STAGING_PUBLIC_KEY; do
    value=$(sed -n "s/^$name=//p" "$file" | tail -1)
    [ -n "$value" ] || fail "$name が空です"
    printf -v "$name" '%s' "$value"
  done
  PAGES_DOMAIN=$(sed -n 's/^PAGES_DOMAIN=//p' "$file" | tail -1)
  for value in "$PRODUCTION_DOMAIN" "$STAGING_DOMAIN" ${PAGES_DOMAIN:+"$PAGES_DOMAIN"}; do
    [[ "$value" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] || fail "ドメインの書き方が正しくありません"
  done
  [ "$PRODUCTION_DOMAIN" != "$STAGING_DOMAIN" ] || fail "本番とステージングのドメインが同じです"
  [ "$PAGES_DOMAIN" != "$PRODUCTION_DOMAIN" ] && [ "$PAGES_DOMAIN" != "$STAGING_DOMAIN" ] || fail "PAGES_DOMAIN は GoTalk と別のドメインにしてください"
  if [ -n "$PAGES_DOMAIN" ]; then
    pages=$(cd "$(dirname "$file")" && pwd)/pages
    check_pages "$pages"
  fi
  [[ "$ADMIN_USER" =~ ^[a-z][a-z0-9_-]*$ && "$ADMIN_USER" != root && "$ADMIN_USER" != gotalk-* && "$ADMIN_USER" != uptime-kuma ]] ||
    fail "ADMIN_USER が正しくありません"
  for value in "$ADMIN_PUBLIC_KEY" "$PRODUCTION_PUBLIC_KEY" "$STAGING_PUBLIC_KEY"; do
    [[ "$value" =~ ^ssh-ed25519\ [A-Za-z0-9+/=]+(\ [A-Za-z0-9@._-]+)?$ ]] && ssh-keygen -l -f /dev/stdin <<<"$value" >/dev/null 2>&1 ||
      fail "公開鍵は ssh-ed25519 の1行で書いてください"
  done
  [ "$(printf '%s\n' "$ADMIN_PUBLIC_KEY" "$PRODUCTION_PUBLIC_KEY" "$STAGING_PUBLIC_KEY" | cut -d' ' -f2 | sort -u | wc -l)" = 3 ] ||
    fail "3つの公開鍵は、別々のものにしてください"
}

render() {
  local options=(-e "s/@PRODUCTION_DOMAIN@/$PRODUCTION_DOMAIN/g" -e "s/@STAGING_DOMAIN@/$STAGING_DOMAIN/g" -e "s/@PAGES_DOMAIN@/${PAGES_DOMAIN:-}/g" -e "s/@ADMIN_USER@/${ADMIN_USER:-}/g")
  # IPv6 の無いサーバーでは、IPv6 で待つ行があると nginx が起動しない
  [ -e /proc/net/if_inet6 ] || options+=(-e '/listen \[::\]/d')
  sed "${options[@]}" "$here/$1"
}

install_packages() {
  say "OS の更新と、使うものを入れる"
  timedatectl set-timezone Asia/Tokyo
  apt-get update -q
  apt-get -yq upgrade
  # slirp4netns が無いと、コンテナからサーバー自身の 127.0.0.1 に届くつなぎ方が選ばれる
  apt-get -yq install ca-certificates curl gnupg ufw unattended-upgrades nginx certbot openssh-server uidmap dbus-user-session slirp4netns
  install -m 644 "$here/apt.conf" /etc/apt/apt.conf.d/99gotalk

  local key
  key=$(mktemp)
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o "$key"
  [ "$(gpg --show-keys --with-colons "$key" 2>/dev/null | awk -F: '$1 == "fpr" {print $10; exit}')" = 9DC858229FC7DD38854AE2D88D81803C0EBFCD88 ] ||
    fail "Docker の配布元の鍵が、公式のものと違います"
  install -m 644 "$key" /etc/apt/keyrings/docker.asc
  rm "$key"
  cat >/etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: $VERSION_CODENAME
Components: stable
Signed-By: /etc/apt/keyrings/docker.asc
EOF
  # root で動く Docker は使わない。入れたときに起動しないよう、先に止めておく
  systemctl mask docker.service docker.socket containerd.service
  apt-get update -q
  apt-get -yq install docker-ce docker-ce-cli docker-ce-rootless-extras docker-compose-plugin containerd.io
}

# メモリの小さいサーバーで、反映や OS の更新のときに足りなくならないようにする
setup_swap() {
  local file="${1:-/swapfile}"
  if [ -z "$(swapon --show=NAME --noheadings)" ]; then
    say "スワップを 2GB 作る"
    # 途中で止まった作りかけも作り直す
    install -m 600 /dev/null "$file"
    fallocate -l 2G "$file"
    mkswap "$file" >/dev/null
    swapon "$file"
  fi
  if [ -f "$file" ] && ! grep -q "^$file " /etc/fstab; then echo "$file none swap sw 0 0" >>/etc/fstab; fi
}

make_user() {
  id "$1" >/dev/null 2>&1 || useradd --create-home --shell "$2" "$1"
  chmod 700 "/home/$1"
}

# 利用者ごとの Docker に命令する
as_user() {
  local user="$1" uid; shift
  uid=$(id -u "$user")
  (cd / && runuser -u "$user" -- env -i HOME="/home/$user" USER="$user" LOGNAME="$user" PATH=/usr/sbin:/usr/bin:/sbin:/bin \
    XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@")
}

# 利用者ごとに root でない Docker を動かす。ほかの利用者のコンテナには触れない
start_docker() {
  local user="$1" uid try
  uid=$(id -u "$user")
  loginctl enable-linger "$user"
  for ((try = 0; try < 30; try++)); do [ ! -S "/run/user/$uid/bus" ] || break; sleep 1; done
  as_user "$user" mkdir -p "/home/$user/.config/docker"
  as_user "$user" tee "/home/$user/.config/docker/daemon.json" >/dev/null <<<'{"log-driver": "local"}'
  as_user "$user" dockerd-rootless-setuptool.sh install
  as_user "$user" systemctl --user enable --now docker.service
  [[ "$(as_user "$user" docker info --format '{{.SecurityOptions}}')" = *rootless* ]] || fail "$user の Docker が root なしで動いていません"
}

setup_users() {
  say "本番・ステージング・見張りの利用者と、それぞれの Docker を作る"
  local environment user
  for environment in production staging; do
    user="gotalk-$environment"
    make_user "$user" /bin/bash
    start_docker "$user"
    as_user "$user" mkdir -p "/home/$user/gotalk-$environment"
  done
  # ステージングは確かめるときだけ動かすので、再起動の後は止まったままにする
  as_user gotalk-staging systemctl --user disable docker.service
  make_user uptime-kuma /usr/sbin/nologin
  start_docker uptime-kuma
  install -m 644 "$here/uptime-kuma.yml" /home/uptime-kuma/compose.yml
  as_user uptime-kuma docker compose -f /home/uptime-kuma/compose.yml up -d
}

setup_ssh() {
  say "SSH を鍵だけにする"
  [[ " $(id -nG "$ADMIN_USER") " = *" sudo "* ]] || fail "$ADMIN_USER が sudo を使えません"
  install -d -m 755 "$keys"
  printf '%s\n' "$ADMIN_PUBLIC_KEY" >"$keys/$ADMIN_USER"
  # 反映用の鍵では、端末も中継も使えない
  printf 'restrict %s\n' "$PRODUCTION_PUBLIC_KEY" >"$keys/gotalk-production"
  printf 'restrict %s\n' "$STAGING_PUBLIC_KEY" >"$keys/gotalk-staging"
  render sshd.conf >/etc/ssh/sshd_config.d/00-gotalk.conf
  if ! sshd -t; then
    rm /etc/ssh/sshd_config.d/00-gotalk.conf
    fail "SSH の設定に間違いがあるので、元に戻しました"
  fi
  systemctl try-reload-or-restart ssh.service
}

setup_firewall() {
  say "外から届く口を SSH・80・443 だけにする"
  ufw default deny incoming
  ufw default allow outgoing
  local port
  for port in 22 80 443; do ufw allow "$port/tcp"; done
  ufw --force enable
}

setup_pages() {
  if [ -z "$PAGES_DOMAIN" ]; then rm -f /etc/nginx/conf.d/gotalk-pages.conf; return 0; fi
  say "動かないページを置く"
  rm -rf /var/www/gotalk-pages.new
  cp -R "$pages" /var/www/gotalk-pages.new
  chown -R root:root /var/www/gotalk-pages.new
  chmod -R u=rwX,go=rX /var/www/gotalk-pages.new
  rm -rf /var/www/gotalk-pages
  mv /var/www/gotalk-pages.new /var/www/gotalk-pages
  render nginx/pages.conf >/etc/nginx/conf.d/gotalk-pages.conf
}

setup_nginx() {
  say "nginx と HTTPS の証明書"
  local domain
  install -d -m 755 /var/www/gotalk-acme
  rm -f /etc/nginx/sites-enabled/default
  render nginx/http.conf >/etc/nginx/conf.d/gotalk-http.conf
  nginx -t
  systemctl enable --now nginx
  systemctl reload nginx
  for domain in "$PRODUCTION_DOMAIN" "$STAGING_DOMAIN" ${PAGES_DOMAIN:+"$PAGES_DOMAIN"}; do
    certbot certonly --non-interactive --agree-tos --register-unsafely-without-email --keep-until-expiring \
      --webroot -w /var/www/gotalk-acme --cert-name "$domain" -d "$domain" --deploy-hook 'systemctl reload nginx' ||
      fail "$domain の証明書を取れませんでした。ドメインの向き先を確かめて、もう一度実行してください"
  done
  install -m 644 "$here/nginx/tls.conf" /etc/nginx/snippets/gotalk-tls.conf
  install -m 644 "$here/nginx/proxy.conf" /etc/nginx/snippets/gotalk-proxy.conf
  render nginx/https.conf >/etc/nginx/conf.d/gotalk-https.conf
  setup_pages
  nginx -t
  systemctl reload nginx
}

# ここから --check でも使う
bad=0
expect() {
  if [ "$2" = "$3" ]; then echo "OK $1"; else echo "NG $1"; bad=1; fi
}
open_ports() {
  ss -Hltn | awk '{print $4}' | grep -vE '^(127\.|\[::1\])' | sed 's/.*://' | sort -nu | xargs
}
check() {
  say "確かめる"
  local user name ssh
  for user in root gotalk-production; do
    ssh=$(sshd -T -C "user=$user,host=h,addr=192.0.2.1")
    for name in "permitrootlogin no" "passwordauthentication no" "kbdinteractiveauthentication no" "authenticationmethods publickey" "allowtcpforwarding no"; do
      expect "SSH ($user): $name" "$(grep -cx "$name" <<<"$ssh")" 1
    done
    expect "SSH ($user): 鍵の置き場所" "$(sed -n 's/^authorizedkeysfile //p' <<<"$ssh")" "$keys/%u"
  done
  expect "外を向いている口は 22・80・443 だけ" "$(open_ports)" "22 80 443"
  expect "ufw が動いている" "$(ufw status | sed -n 's/^Status: //p')" active
  expect "ufw で開けた口は 22・80・443 だけ" "$(ufw status | awk '/ALLOW/ {print $1}' | sort -nu | xargs)" "22/tcp 80/tcp 443/tcp"
  expect "root の Docker が動いていない" "$(systemctl is-active docker.service || true)" inactive
  expect "スワップがある" "$([ -n "$(swapon --show=NAME --noheadings)" ] && echo yes)" yes
  expect "スワップが再起動の後も付く" "$(awk '$1 !~ /^#/ && $3 == "swap" {print "yes"; exit}' /etc/fstab)" yes
  expect "安全の更新が自動" "$(apt-config shell v APT::Periodic::Unattended-Upgrade)" "v='1'"
  for user in gotalk-production gotalk-staging uptime-kuma; do
    expect "$user のフォルダを、ほかの利用者が見られない" "$(stat -c %a "/home/$user")" 700
    expect "$user が管理者の権限を持たない" "$(id -nG "$user" | tr ' ' '\n' | grep -cxE 'sudo|docker|adm|root')" 0
  done
  [ "$bad" = 0 ] || fail "上の NG を直してください"
}

main() {
  [ "$(id -u)" = 0 ] || fail "sudo を付けて実行してください"
  if [ "${1:-}" = --check ]; then check; return; fi
  load_settings "${1:-/nonexistent}"
  # shellcheck source=/dev/null
  . /etc/os-release
  [[ "${ID:-}" = ubuntu && "${VERSION:-}" = *LTS* ]] || fail "Ubuntu の LTS ではありません"
  setup_swap
  install_packages
  setup_firewall
  setup_ssh
  setup_users
  setup_nginx
  check
}

# テストから関数だけを読み込めるようにする
[ "${BASH_SOURCE[0]}" != "$0" ] || main "$@"
