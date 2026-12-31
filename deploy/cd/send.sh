#!/usr/bin/env bash
# GitHub Actions からサーバーへ、bundle と server-deploy.sh を送って動かす。
#   send.sh deploy <production|staging> <bundle.tar> <bundle の SHA-256> <sha> <rollback: true|false>
#   send.sh stop-unverified <production|staging>
# 環境変数: SSH_HOST、SSH_USER、SSH_KEY、SSH_KNOWN_HOSTS、GITHUB_OUTPUT
set -euo pipefail

command="$1" environment="$2"
here=$(cd "$(dirname "$0")" && pwd)
: "${SSH_HOST:?}" "${SSH_USER:?}" "${SSH_KEY:?}" "${SSH_KNOWN_HOSTS:?}"

local_dir=$(mktemp -d)
remote_dir=""
cleanup() {
  [ -z "$remote_dir" ] || remote "rm -rf -- $remote_dir" || true
  rm -rf "$local_dir"
}
trap cleanup EXIT

(umask 077; printf '%s\n' "$SSH_KEY" >"$local_dir/key"; printf '%s\n' "$SSH_KNOWN_HOSTS" >"$local_dir/known_hosts")
# 知らないサーバーにはつながない（known_hosts に無ければ失敗）
options=(-i "$local_dir/key" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes
  -o "UserKnownHostsFile=$local_dir/known_hosts" -o ConnectTimeout=20 -o ServerAliveInterval=15 -o ServerAliveCountMax=8)
remote() { ssh "${options[@]}" "$SSH_USER@$SSH_HOST" "$@"; }

remote_dir=$(remote 'mktemp -d /tmp/gotalk-cd.XXXXXXXXXX')
if ! [[ "$remote_dir" =~ ^/tmp/gotalk-cd\.[A-Za-z0-9]{10}$ ]]; then
  remote_dir=""
  echo "::error::サーバーに一時フォルダを作れません"
  exit 1
fi

files=("$here/server-deploy.sh")
args="$command $environment"
if [ "$command" = deploy ]; then
  bundle="$3" digest="$4" sha="$5" rollback="$6"
  [[ "$digest" =~ ^[0-9a-f]{64}$ && "$sha" =~ ^[0-9a-f]{40}$ && "$rollback" =~ ^(true|false)$ ]] || {
    echo "::error::渡された値が正しくありません"
    exit 1
  }
  cp "$bundle" "$local_dir/bundle.tar"
  files+=("$local_dir/bundle.tar")
  args="$args $remote_dir/bundle.tar $digest $sha $rollback"
fi
scp -q "${options[@]}" "${files[@]}" "$SSH_USER@$SSH_HOST:$remote_dir/"

code=0
remote "bash $remote_dir/server-deploy.sh $args" | tee "$local_dir/log" || code=$?
for name in RESULT PREVIOUS; do
  value=$(sed -n "s/^GOTALK_$name=\([A-Za-z0-9:-]*\)$/\1/p" "$local_dir/log" | tail -1)
  [ -z "$value" ] || echo "$(tr '[:upper:]' '[:lower:]' <<<"$name")=$value" >>"$GITHUB_OUTPUT"
done
exit "$code"
