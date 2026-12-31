#!/usr/bin/env bash
# ステージングの run が作った bundle を取り、コミットと run の番号が合うかを確かめる。
#   fetch-bundle.sh <staging_run_id> <sha> <置くフォルダ> [期待する SHA-256]
set -euo pipefail

run_id="$1" sha="$2" dir="$3"
mkdir -p "$dir"
gh run download "$run_id" --repo "$REPO" --name gotalk-release --dir "$dir"
manifest=$(tar -xOf "$dir/bundle.tar" manifest)
if ! grep -qxF "SHA=$sha" <<<"$manifest" || ! grep -qxF "RUN_ID=$run_id" <<<"$manifest"; then
  echo "::error::ステージングで確かめたものが、指定したコミット $sha と違います"
  exit 1
fi
if [ $# -ge 4 ] && [ "$(sha256sum "$dir/bundle.tar" | cut -d' ' -f1)" != "$4" ]; then
  echo "::error::反映するものが、許可されたものと違います。反映しません"
  exit 1
fi
