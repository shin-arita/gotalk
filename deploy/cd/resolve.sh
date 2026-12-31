#!/usr/bin/env bash
# 反映してよいコミットと、出来上がったものを確かめる（GitHub Actions の resolve job で動かす）。
#   resolve.sh staging <sha>
#   resolve.sh production <sha> <staging_run_id> <bundle を置くフォルダ>
# 環境変数: GH_TOKEN、REPO、REF、GITHUB_OUTPUT
set -euo pipefail

die() { echo "::error::$*"; exit 1; }

mode="${1:-}"
sha="${2:-}"

[ "${REF:-}" = "refs/heads/main" ] || die "main から起動してください（ref: ${REF:-なし}）"
[[ "$sha" =~ ^[0-9a-f]{40}$ ]] || die "コミットは 40 桁の SHA で指定してください"

status=$(gh api "repos/$REPO/compare/$sha...main" --jq .status) || die "コミット $sha を確かめられません"
[ "$status" = "identical" ] || [ "$status" = "ahead" ] || die "コミット $sha は main にありません（$status）"

ci=$(gh api "repos/$REPO/actions/workflows/ci.yml/runs?head_sha=$sha&event=push&branch=main&status=success" --jq .total_count)
[ "$ci" -ge 1 ] || die "コミット $sha は、main への push の CI が成功していません"

case "$mode" in
  staging) ;;
  production)
    run_id="${3:-}"
    dir="${4:?}"
    [[ "$run_id" =~ ^[1-9][0-9]*$ ]] || die "ステージングの run の番号が正しくありません"
    run=$(gh api "repos/$REPO/actions/runs/$run_id") || die "ステージングの run $run_id がありません"
    jq -e --arg repo "$REPO" '
      (.path | split("@")[0]) == ".github/workflows/cd-staging.yml" and
      .event == "workflow_dispatch" and .head_branch == "main" and
      .head_repository.full_name == $repo and
      .status == "completed" and .conclusion == "success"' <<<"$run" >/dev/null ||
      die "run $run_id は、成功したステージングの反映ではありません"
    bash "$(dirname "$0")/fetch-bundle.sh" "$run_id" "$sha" "$dir"
    digest=$(sha256sum "$dir/bundle.tar" | cut -d' ' -f1)
    echo "bundle_sha256=$digest" >>"$GITHUB_OUTPUT"
    echo "出来上がったもの（SHA-256）: $digest"
    ;;
  *) die "使い方が違います" ;;
esac
echo "反映するコミット: $sha"
