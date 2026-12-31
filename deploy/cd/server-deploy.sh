#!/usr/bin/env bash
# サーバーの上で動く反映の処理。GitHub Actions が send.sh で送って動かす。
#   deploy <production|staging> <bundle.tar> <SHA-256> <sha> <rollback: true|false>
#   stop-unverified <production|staging>  確かめの途中で切れた版が残っていれば止める
#   check <production|staging>            フォルダの見覚えのない変更を表示する
#   accept <production|staging>           今のフォルダの中身を正しいものとして記録する（人が中身を見てから使う）
#
# 終わりに GOTALK_RESULT を出す。
#   deployed     新しい版を確かめて公開した
#   unchanged    公開中の版に触れずに終わった
#   stopped      起動した版を確かめられず、公開を止めた
#   stop-failed  止めることにも失敗した。人がすぐに見る
set -Eeuo pipefail
umask 077
export LC_ALL=C

command="${1:-}" environment="${2:-}"
case "$environment" in
  production) frontend_port=5173 backend_port=8080 monthly_units=3000 ;;
  staging) frontend_port=5174 backend_port=8081 monthly_units=1000 ;;
  *) echo "環境の名前が正しくありません"; exit 1 ;;
esac
app="$HOME/gotalk-$environment"
inventory="$app/state/inventory"
health_tries="${GOTALK_HEALTH_TRIES:-30}"
health_wait="${GOTALK_HEALTH_WAIT:-2}"

work=""
release_files=(manifest docker-compose.yml docker-compose.staging.yml compose.release.yml)
started=false
stopped_earlier=false
id=""

# 記録（state/inventory）の中身。1つのファイルにまとめて一度に置き換えるので、途中で切れても食い違わない
verified=""        # 確かめ済みの版
verified_before="" # その前の確かめ済みの版
pending=""         # 起動したが、まだ確かめていない版
unfinished=()      # 作る途中か消す途中の版のフォルダ。途中で切れたら、次の反映が消す
files=""           # フォルダの中身の一覧

say() { echo "$*" || true; }
fail() { say "エラー: $*"; exit 1; }

save() {
  {
    echo "verified $verified"
    echo "verified-before $verified_before"
    echo "pending $pending"
    [ "${#unfinished[@]}" -eq 0 ] || printf 'unfinished %s\n' "${unfinished[@]}"
    [ -z "$files" ] || sed 's/^/file /' <<<"$files"
  } >"$inventory.new"
  mv -f "$inventory.new" "$inventory"
}
load() {
  verified="" verified_before="" pending="" unfinished=() files=""
  [ -f "$inventory" ] || return 0
  verified=$(sed -n 's/^verified //p' "$inventory")
  verified_before=$(sed -n 's/^verified-before //p' "$inventory")
  pending=$(sed -n 's/^pending //p' "$inventory")
  mapfile -t unfinished < <(sed -n 's/^unfinished //p' "$inventory")
  files=$(sed -n 's/^file //p' "$inventory")
}
# 一覧から、版のフォルダ1つを除く
without() { grep -vE "^[^ ]+ [^ ]+ [^ ]+ releases/$1(/| )" || true; }

# フォルダの中身の一覧（種類、権限、持ち主、名前、中身の SHA-256 かリンク先）
listing() {
  local from="$1" kind mode owner path sum
  while IFS= read -r -d '' kind && IFS= read -r -d '' mode && IFS= read -r -d '' owner && IFS= read -r -d '' path; do
    sum=-
    case "$kind" in
      f) sum=$(sha256sum <"$path") || return 1; sum=${sum%% *} ;;
      l) sum=$(readlink "$path") || return 1 ;;
    esac
    printf '%s %s %s %q %q\n' "$kind" "$mode" "$owner" "${path#"$app"/}" "$sum"
  done < <(find "$from" ! -path "$app" ! -path "$inventory" ! -path "$inventory.new" -printf '%y\0%m\0%U:%G\0%p\0') | sort
}

# CD のログは公開されるので、deploy では件数だけを出す。名前は、サーバーの上で check を実行して見る
check_folder() {
  [ -f "$app/.env" ] && [ ! -L "$app/.env" ] || fail "設定のファイル .env がありません"
  [ -f "$inventory" ] || fail "フォルダの記録がありません。中身を見てから accept を実行してください"
  local now changed name
  now=$(listing "$app")
  for name in ${unfinished[@]+"${unfinished[@]}"}; do now=$(without "$name" <<<"$now"); done
  if [ "$now" != "$files" ]; then
    changed=$(diff <(echo "$files") <(echo "$now") | sed -n 's/^[<>] [^ ]* [^ ]* [^ ]* \(.*\) [^ ]*$/  \1/p' | sort -u) || true
    [ "$command" != check ] || say "$changed"
    fail "サーバーのフォルダに、見覚えのない変更が $(grep -c . <<<"$changed" || true) 件あります。反映しません"
  fi
}

lock() {
  exec 9>"$HOME/.gotalk-deploy.lock"
  flock -w 600 9 || fail "ほかの反映が終わらないため、ロックを取れませんでした"
}

# id は <sha>-<staging の run_id>
compose() {
  local release="$1"; shift
  local options=(-f "$app/releases/$release/docker-compose.yml")
  [ "$environment" = production ] || options+=(-f "$app/releases/$release/docker-compose.staging.yml")
  options+=(-f "$app/releases/$release/compose.release.yml")
  # .env に COMPOSE_* やポートが書かれていても、ここで渡す値が優先される
  env -u COMPOSE_FILE -u COMPOSE_PROFILES \
    CONTAINER_PREFIX="gotalk-$environment" FRONTEND_PORT="$frontend_port" BACKEND_PORT="$backend_port" \
    FRONTEND_IMAGE="gotalk-release/frontend:$release" BACKEND_IMAGE="gotalk-release/backend:$release" \
    COMPOSE_PROFILES="" MONTHLY_QUOTA_UNITS="$monthly_units" \
    docker compose --env-file "$app/.env" --project-directory "$app/releases/$release" \
    -p "gotalk-$environment" "${options[@]}" "$@"
}

# 確かめ済みで、いま失敗した版ではないもの
report_previous() {
  local candidate
  for candidate in "$verified" "$verified_before"; do
    if [ -n "$candidate" ] && [ "$candidate" != "$1" ]; then
      say "GOTALK_PREVIOUS=${candidate/-/:}"
      return
    fi
  done
  say "GOTALK_PREVIOUS=none"
}

# 2つとも、確かめ済みの版のまま入れ替わっていないか。確かめた版だけが unless-stopped になっている
still_public() {
  local service
  [ -n "$verified" ] || return 1
  for service in frontend backend; do
    [ "$(docker inspect --format '{{.Config.Image}} {{.State.Running}} {{.HostConfig.RestartPolicy.Name}}' "gotalk-$environment-$service" 2>/dev/null)" = \
      "gotalk-release/$service:$verified true unless-stopped" ] || return 1
  done
}

stop_release() {
  if still_public; then
    # 起動を記録した直後に切れた場合
    pending=""
    save
    say "公開中の版には触れていません"
    say "GOTALK_RESULT=unchanged"
    report_previous "$1"
    return
  fi
  say "確かめの済んでいない版 $1 を止めます"
  if compose "$1" down --timeout 40 && pending="" && save; then
    say "GOTALK_RESULT=stopped"
  else
    say "GOTALK_RESULT=stop-failed"
  fi
  report_previous "$1"
}

finish() {
  local code=$?
  trap - EXIT
  trap '' HUP INT TERM PIPE
  set +e
  if [ "$command" = deploy ] && [ "$code" -ne 0 ]; then
    load
    # 起動の前に必ず pending を記録するので、記録が無ければ起動していない
    if [ -n "$pending" ]; then
      stop_release "$pending"
    elif $started && [ "$verified" = "$id" ]; then
      # 確かめと記録まで終わっている。残りは片付けだけ
      say "公開はできています（片付けの途中で切れました）"
      say "GOTALK_RESULT=deployed"
      code=0
    elif $stopped_earlier; then
      say "前の反映が残した、確かめの済んでいない版だけを止めました。いまは公開していません"
      say "GOTALK_RESULT=stopped"
      report_previous "$id"
    else
      say "公開中の版には触れていません"
      say "GOTALK_RESULT=unchanged"
      report_previous "$id"
    fi
  fi
  [ -z "$work" ] || rm -rf "$work"
  exit "$code"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
trap '' PIPE

field() { sed -n "s/^$2=\([A-Za-z0-9]*\)$/\1/p" "$1"; }

running_image() { docker inspect --format '{{.Image}} {{.State.Running}} {{.RestartCount}}' "gotalk-$environment-$1"; }

healthy() {
  local body code
  [ "$(running_image frontend)" = "$frontend_image true 0" ] || return 1
  [ "$(running_image backend)" = "$backend_image true 0" ] || return 1
  code=$(curl -s -o /dev/null -m 5 -w '%{http_code}' "http://127.0.0.1:$frontend_port/") || return 1
  [ "$code" = 200 ] || return 1
  body=$(curl -fsS -m 5 "http://127.0.0.1:$backend_port/health") || return 1
  [[ "$body" =~ ^[[:space:]]*\{\"status\":\"ok\"\}[[:space:]]*$ ]]
}

wait_healthy() {
  local try good=0
  for ((try = 0; try < health_tries; try++)); do
    if healthy 2>/dev/null; then good=$((good + 1)); else good=0; fi
    [ "$good" -lt 3 ] || return 0
    sleep "$health_wait"
  done
  return 1
}

# 確かめ済みの2つの版だけを残す
prune() {
  local dir name image
  for dir in "$app"/releases/*/; do
    name=$(basename "$dir")
    [ "$name" = "$verified" ] || [ "$name" = "$verified_before" ] || unfinished+=("$name")
  done
  for name in ${unfinished[@]+"${unfinished[@]}"}; do files=$(without "$name" <<<"$files"); done
  save
  clean_unfinished
  # 別の環境が使っているイメージは、docker が消さずに断る
  for image in frontend backend; do
    docker image ls --format '{{.Repository}}:{{.Tag}}' "gotalk-release/$image" | while read -r name; do
      [ -d "$app/releases/${name##*:}" ] || docker image rm "$name" >/dev/null 2>&1 || true
    done
  done
}

clean_unfinished() {
  local name
  for name in ${unfinished[@]+"${unfinished[@]}"}; do
    [[ "$name" =~ ^[0-9a-f]{40}-[0-9]+$ ]] || fail "記録の中身が正しくありません"
    rm -rf "${app:?}/releases/$name"
  done
  unfinished=()
  save
}

deploy() {
  local bundle="$1" digest="$2" sha="$3" rollback="$4" release number last_number name
  lock
  load
  if [ -n "$pending" ]; then
    # 前の反映が確かめの途中で切れている。残っていれば先に止める
    id="$pending"
    if ! still_public; then
      compose "$id" down --timeout 40
      stopped_earlier=true
    fi
    pending=""
    save
  fi
  check_folder
  clean_unfinished
  [ "$(sha256sum "$bundle" | cut -d' ' -f1)" = "$digest" ] || fail "届いたものが、許可されたものと違います。反映しません"

  work=$(mktemp -d)
  tar -C "$work" --no-same-owner --no-same-permissions -xf "$bundle" \
    "${release_files[@]}" images.tar
  [ "$(field "$work/manifest" SHA)" = "$sha" ] || fail "届いたもののコミットが、許可されたコミットと違います。反映しません"
  release="$sha-$(field "$work/manifest" RUN_ID)"
  [[ "$release" =~ ^[0-9a-f]{40}-[0-9]+$ ]] || fail "届いたものの番号が正しくありません"
  number=$(field "$work/manifest" RUN_NUMBER)
  [[ "$number" =~ ^[0-9]+$ ]] || fail "届いたものの番号が正しくありません"
  id="$release"

  # 古い許可を後から通して、知らないうちに前の版へ戻ることを防ぐ
  if [ -n "$verified" ] && [ "$rollback" != true ]; then
    last_number=$(field "$app/releases/$verified/manifest" RUN_NUMBER)
    [ "$number" -ge "$last_number" ] || fail "公開中の版より前の版です。戻すときは rollback を選んでください"
  fi

  docker load -i "$work/images.tar" >/dev/null
  frontend_image=$(docker image inspect --format '{{.Id}}' "gotalk-release/frontend:$release")
  backend_image=$(docker image inspect --format '{{.Id}}' "gotalk-release/backend:$release")

  if [ -d "$app/releases/$release" ]; then
    for name in "${release_files[@]}"; do
      cmp -s "$work/$name" "$app/releases/$release/$name" || fail "同じ番号の版と中身が違います。反映しません"
    done
  else
    unfinished=("$release")
    save
    mkdir "$app/releases/$release"
    for name in "${release_files[@]}"; do cp "$work/$name" "$app/releases/$release/"; done
    files=$({ echo "$files"; listing "$app/releases/$release"; } | sort)
    unfinished=()
    save
  fi
  compose "$release" config -q

  started=true
  pending="$release"
  save
  compose "$release" up -d --no-build --force-recreate --remove-orphans
  wait_healthy || fail "画面か /health を確かめられませんでした"
  docker update --restart unless-stopped "gotalk-$environment-frontend" "gotalk-$environment-backend" >/dev/null

  [ "$verified" = "$release" ] || verified_before="$verified"
  verified="$release"
  pending=""
  save
  say "公開した版: $sha"
  say "GOTALK_RESULT=deployed"
  prune
}

case "$command" in
  deploy) deploy "${3:?}" "${4:?}" "${5:?}" "${6:?}" ;;
  stop-unverified)
    lock
    load
    if [ -n "$pending" ]; then stop_release "$pending"; else say "確かめの途中の版はありません"; fi
    ;;
  check) load; check_folder; say "見覚えのない変更はありません" ;;
  accept)
    lock
    [ -f "$app/.env" ] && [ ! -L "$app/.env" ] || fail "設定のファイル .env がありません"
    mkdir -p "$app/state" "$app/releases"
    load
    unfinished=()
    files=$(listing "$app")
    save
    say "今のフォルダの中身を記録しました"
    ;;
  *) fail "使い方が違います" ;;
esac
