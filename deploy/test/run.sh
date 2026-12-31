#!/usr/bin/env bash
# 反映の仕組みのテスト。docker・curl・gh・ssh は deploy/test/fake の代わりを使うので、どこにもつながらない
set -uo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
export PATH="$root/deploy/test/fake:$PATH"
export REPO=owner/repo REF=refs/heads/main GOTALK_HEALTH_TRIES=4 GOTALK_HEALTH_WAIT=0
A=$(printf 'a%.0s' {1..40}) B=$(printf 'b%.0s' {1..40}) C=$(printf 'c%.0s' {1..40})
passed=0 failed=0

fail() { echo "    $*"; return 1; }
has() { grep -qF -- "$1" <<<"$out" || fail "出力に「$1」がない: $out"; }
hasnt() { ! grep -qF -- "$1" <<<"$out" || fail "出力に「$1」がある: $out"; }
called() { grep -qF -- "$1" "$FAKE/calls" || fail "「$1」が呼ばれていない"; }
not_called() { ! grep -qF -- "$1" "$FAKE/calls" || fail "「$1」が呼ばれた"; }

# bundle <sha> <run_id> <run_number>
bundle() {
  local d="$T/b"; rm -rf "$d"; mkdir "$d"
  printf 'SHA=%s\nRUN_ID=%s\nRUN_NUMBER=%s\n' "$1" "$2" "$3" >"$d/manifest"
  touch "$d/images.tar" "$d/docker-compose.yml" "$d/docker-compose.staging.yml" "$d/compose.release.yml"
  tar -C "$d" -cf "$FAKE/bundle.tar" manifest images.tar docker-compose.yml docker-compose.staging.yml compose.release.yml
}
server() { out=$(bash "$root/deploy/cd/server-deploy.sh" "$@" 2>&1); code=$?; }
digest() { sha256sum "$FAKE/bundle.tar" | cut -d' ' -f1; }
# release <sha> <run_id> <run_number> [rollback] [環境]
release() { bundle "$1" "$2" "$3"; server deploy "${5:-production}" "$FAKE/bundle.tar" "$(digest)" "$1" "${4:-false}"; }
ok() { [ "$code" -eq 0 ] || fail "失敗した（$code）: $out"; }
ng() { [ "$code" -ne 0 ] || fail "成功してしまった: $out"; }
record_of() { sed -n "s/^$1 //p" "$HOME/gotalk-production/state/inventory"; }
verified() { record_of verified; }

test_deploy_success() {
  release $A 11 1 && ok && has GOTALK_RESULT=deployed && [ "$(verified)" = "$A-11" ] &&
    called "ports 5173 8080 prefix gotalk-production month 3000" && called "update --restart unless-stopped" &&
    not_called docker-compose.staging.yml && [ -z "$(record_of pending)" ]
}
test_second_deploy_is_not_blocked_by_own_changes() { release $A 11 1 && ok && release $B 12 2 && ok && server check production && ok; }
test_staging_uses_its_own_place_and_ports() {
  release $A 11 1 false staging && ok && called "ports 5174 8081 prefix gotalk-staging month 1000" && called docker-compose.staging.yml &&
    [ -z "$(verified)" ] && server check production && ok
}
test_only_verified_two_releases_are_kept() {
  release $A 11 1 && release $B 12 2 && release $C 13 3 && ok && [ "$(ls "$HOME/gotalk-production/releases" | wc -l)" = 2 ] &&
    [ ! -d "$HOME/gotalk-production/releases/$A-11" ]
}
unknown_change_stops() { release $B 12 2 && ng && has 見覚えのない変更 && has GOTALK_RESULT=unchanged && not_called "gotalk-release/frontend:$B"; }
test_unknown_file_stops_before_deploy() { release $A 11 1; touch "$HOME/gotalk-production/extra-name"; unknown_change_stops && hasnt extra-name; }
test_unknown_hidden_file_in_release_stops() { release $A 11 1; touch "$HOME/gotalk-production/releases/$A-11/.x"; unknown_change_stops; }
test_changed_compose_file_stops() { release $A 11 1; echo x >>"$HOME/gotalk-production/releases/$A-11/docker-compose.yml"; unknown_change_stops; }
test_changed_env_stops() { release $A 11 1; echo X=1 >>"$HOME/gotalk-production/.env"; unknown_change_stops; }
test_changed_mode_stops() { release $A 11 1; chmod 666 "$HOME/gotalk-production/.env"; unknown_change_stops; }
test_missing_file_stops() { release $A 11 1; rm "$HOME/gotalk-production/releases/$A-11/manifest"; unknown_change_stops; }
test_symlink_and_odd_names_stop() { release $A 11 1; ln -s /etc "$HOME/gotalk-production/a"$'\n'"b"; unknown_change_stops; }
test_check_shows_names_and_accept_records() {
  touch "$HOME/gotalk-production/extra-name"; server check production; ng && has extra-name &&
    server accept production && ok && server check production && ok
}
test_no_record_stops() { rm -rf "$HOME/gotalk-production/state"; release $A 11 1; ng && has GOTALK_RESULT=unchanged && not_called "compose"; }
test_different_bundle_stops() {
  bundle $A 11 1; local d; d=$(digest); bundle $A 11 2; server deploy production "$FAKE/bundle.tar" "$d" $A false
  ng && has 許可されたものと違います && has GOTALK_RESULT=unchanged && not_called docker
}
test_different_commit_stops() { bundle $B 11 1; server deploy production "$FAKE/bundle.tar" "$(digest)" $A false; ng && not_called docker; }
stopped() { ng && has GOTALK_RESULT=stopped && has "GOTALK_PREVIOUS=$1" && [ ! -e "$FAKE/up" ] && [ -z "$(record_of pending)" ]; }
test_bad_page_stops_public_without_previous() { echo 500 >"$FAKE/page"; release $A 11 1; stopped none && [ -z "$(verified)" ]; }
test_bad_health_reports_previous() {
  release $A 11 1; echo '{"status":"ng"}' >"$FAKE/health"; release $B 12 2; stopped "$A:11" && [ "$(verified)" = "$A-11" ]
}
test_wrong_running_image_stops() { touch "$FAKE/wrong-image"; release $A 11 1; stopped none; }
test_failed_up_stops() { release $A 11 1; touch "$FAKE/fail-up"; release $B 12 2; stopped "$A:11"; }
test_failed_config_keeps_public_version() {
  release $A 11 1; touch "$FAKE/fail-config"; release $B 12 2; ng && has GOTALK_RESULT=unchanged && grep -q "$A" "$FAKE/up"
}
test_failed_stop_is_reported() { touch "$FAKE/fail-down" "$FAKE/fail-up"; release $A 11 1; ng && has GOTALK_RESULT=stop-failed; }
test_after_failure_next_deploy_works() {
  release $A 11 1; echo 500 >"$FAKE/page"; release $B 12 2; rm "$FAKE/page"; release $C 13 3 && ok && [ "$(verified)" = "$C-13" ]
}
test_previous_version_can_be_deployed_again_after_failure() {
  release $A 11 1; echo 500 >"$FAKE/page"; release $B 12 2; rm "$FAKE/page"; release $A 11 1 && ok
}
test_lost_connection_stops() { echo HUP >"$FAKE/kill"; release $A 11 1; stopped none; }
test_killed_script_is_stopped_later() {
  echo KILL >"$FAKE/kill"; release $A 11 1; ng && [ -e "$FAKE/up" ] || return 1
  server stop-unverified production; ok && has GOTALK_RESULT=stopped && [ ! -e "$FAKE/up" ]
}
test_killed_script_is_stopped_by_next_deploy() {
  echo KILL >"$FAKE/kill"; release $A 11 1; rm "$FAKE/kill"; touch "$FAKE/fail-config"; release $B 12 2
  ng && has GOTALK_RESULT=stopped && [ ! -e "$FAKE/up" ]
}
test_stop_unverified_keeps_verified_version() { release $A 11 1; server stop-unverified production; ok && hasnt GOTALK_RESULT && [ -e "$FAKE/up" ]; }
# 記録を書き換えるたび、版のフォルダを作る・消すたびに、その直後で処理を落とす。
# どこで落ちても、確かめていない版は残らず、人の手なしで次の反映ができる
test_interrupted_anywhere_can_deploy_again() {
  local point signal steps=0 home="$HOME" fake="$FAKE"
  for signal in TERM KILL; do
    for point in $(seq 1 30); do
      export HOME="$T/h$signal$point" FAKE="$T/f$signal$point"; cp -R "$home" "$HOME"; cp -R "$fake" "$FAKE"
      release $A 11 1; ok || return 1
      release $B 12 2; ok || return 1
      bundle $C 13 3; : >"$FAKE/steps"
      BREAK_AT=$point BREAK_SIGNAL=$signal server deploy production "$FAKE/bundle.tar" "$(digest)" $C false
      [ "$(wc -l <"$FAKE/steps")" -ge "$point" ] || break
      steps=$((steps + 1))
      if ! grep -q "compose .*$C-13.* up " "$FAKE/calls" && [ ! -e "$FAKE/up" ]; then
        fail "$signal $point: 起動の前なのに、公開中の版が止まった"; return 1
      fi
      server stop-unverified production; ok || return 1
      if [ -e "$FAKE/up" ] && ! grep -q "$(verified)" "$FAKE/up"; then fail "$signal $point: 確かめていない版が残った"; return 1; fi
      release $B 12 2 true; ok || { fail "$signal $point: 次の反映ができない"; return 1; }
    done
  done
  [ "$steps" -ge 16 ] || fail "試した場所が少ない: $steps"
}
test_older_version_needs_rollback() { release $B 12 2; release $A 11 1; ng && has GOTALK_RESULT=unchanged && release $A 11 1 true && ok; }

good_run() {
  jq -n '{path: ".github/workflows/cd-staging.yml", event: "workflow_dispatch", head_branch: "main",
    head_repository: {full_name: "owner/repo"}, status: "completed", conclusion: "success"}' >"$FAKE/run.json"
}
resolve() { export GITHUB_OUTPUT="$T/output"; : >"$GITHUB_OUTPUT"; out=$(bash "$root/deploy/cd/resolve.sh" "$@" 2>&1); code=$?; }
prod() { resolve production $A 11 "$T/dl"; }
test_resolve_staging_accepts_main() { resolve staging $A && ok && echo ahead >"$FAKE/compare" && resolve staging $A && ok; }
test_resolve_rejects_commit_not_on_main() { for s in behind diverged; do echo $s >"$FAKE/compare"; resolve staging $A; ng || return 1; prod; ng || return 1; done; }
test_resolve_rejects_without_ci() { echo 0 >"$FAKE/ci"; resolve staging $A; ng && prod && ng; }
test_resolve_rejects_other_ref() { REF=refs/heads/x resolve staging $A; ng && has main; }
test_resolve_rejects_bad_sha() { resolve staging main; ng && resolve staging "${A:1}" && ng; }
test_resolve_production_fixes_the_bundle() { bundle $A 11 1; prod; ok && grep -qx "bundle_sha256=$(digest)" "$GITHUB_OUTPUT"; }
test_resolve_production_rejects_other_runs() {
  bundle $A 11 1
  local change
  for change in '.conclusion="failure"' '.status="in_progress"' '.path=".github/workflows/ci.yml"' '.event="pull_request"' \
    '.head_branch="x"' '.head_repository.full_name="fork/repo"'; do
    good_run; jq "$change" "$FAKE/run.json" >"$T/r" && mv "$T/r" "$FAKE/run.json"
    prod; ng && has 成功したステージング || { echo "    $change"; return 1; }
  done
}
test_resolve_production_rejects_other_commit() { bundle $B 11 1; prod; ng && has 違います; }
test_resolve_production_rejects_other_run_number() { bundle $A 12 1; prod; ng; }
test_fetch_rejects_changed_bundle() {
  bundle $A 11 1; local d; d=$(digest); bundle $A 11 2
  out=$(bash "$root/deploy/cd/fetch-bundle.sh" 11 $A "$T/dl" "$d" 2>&1); code=$?; ng && has 許可されたものと違います
}
send() { export GITHUB_OUTPUT="$T/output"; : >"$GITHUB_OUTPUT"
  out=$(SSH_HOST=h SSH_USER=u SSH_KEY=secret-key SSH_KNOWN_HOSTS=k bash "$root/deploy/cd/send.sh" "$@" 2>&1); code=$?; }
test_send_deploys_and_cleans_up() {
  bundle $A 11 1; send deploy production "$FAKE/bundle.tar" "$(digest)" $A false
  ok && grep -qx result=deployed "$GITHUB_OUTPUT" && hasnt secret-key && called StrictHostKeyChecking=yes && called "rm -rf -- /tmp/gotalk-cd."
}
test_send_reports_failure() {
  echo 500 >"$FAKE/page"; bundle $A 11 1; send deploy production "$FAKE/bundle.tar" "$(digest)" $A false
  ng && grep -qx result=stopped "$GITHUB_OUTPUT" && grep -qx previous=none "$GITHUB_OUTPUT"
}
test_send_rejects_bad_values() { bundle $A 11 1; send deploy production "$FAKE/bundle.tar" "$(digest)" "$A;id" false; ng && not_called server-deploy.sh; }
test_workflows() { out=$(ruby "$root/deploy/test/workflows.rb" "$root" 2>&1) || fail "$out"; }

for t in $(declare -F | awk '$3 ~ /^test_/ {print $3}'); do
  T=$(mktemp -d); export FAKE="$T/fake" HOME="$T/home"; mkdir -p "$FAKE" "$HOME/gotalk-production" "$HOME/gotalk-staging"; : >"$FAKE/calls"
  echo identical >"$FAKE/compare"; echo 1 >"$FAKE/ci"; good_run
  for e in production staging; do echo OPENAI_API_KEY=x >"$HOME/gotalk-$e/.env"; bash "$root/deploy/cd/server-deploy.sh" accept $e >/dev/null; done
  if $t; then passed=$((passed + 1)); else failed=$((failed + 1)); echo "NG $t"; fi
  rm -rf "$T"
done
echo "成功 $passed 件、失敗 $failed 件"
[ "$failed" -eq 0 ]
