#!/usr/bin/env bash
# イメージを一度だけ build し、反映に要るものを1つのファイル（bundle.tar）にまとめる。
# ステージングと本番は、この同じファイルを使う。
#   build-bundle.sh <ソースのフォルダ> <sha> <run_id> <run_number> <出力するファイル>
set -euo pipefail

src="$1" sha="$2" run_id="$3" run_number="$4" out="$5"
tag="$sha-$run_id"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

docker build --pull -t "gotalk-release/frontend:$tag" "$src/frontend"
docker build --pull -t "gotalk-release/backend:$tag" "$src/backend"

# 開発用サーバー（Vite）で動くイメージは公開しない
if docker run --rm --entrypoint sh "gotalk-release/frontend:$tag" -c 'command -v node || command -v npm'; then
  echo "::error::frontend のイメージに Node.js が入っています。出来上がったファイルだけを配るイメージにしてください"
  exit 1
fi

docker save -o "$work/images.tar" "gotalk-release/frontend:$tag" "gotalk-release/backend:$tag"
cp "$src/docker-compose.yml" "$src/docker-compose.staging.yml" "$src/deploy/compose.release.yml" "$work/"
printf 'SHA=%s\nRUN_ID=%s\nRUN_NUMBER=%s\n' "$sha" "$run_id" "$run_number" >"$work/manifest"
tar -C "$work" -cf "$out" manifest docker-compose.yml docker-compose.staging.yml compose.release.yml images.tar
