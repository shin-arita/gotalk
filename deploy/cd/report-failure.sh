#!/usr/bin/env bash
# 本番の反映の失敗を、Issue にして有田さんに知らせる。公開のリポジトリなので、サーバーの住所やログは書かない
# 環境変数: GH_TOKEN、REPO、OWNER、SHA、RESULT、PREVIOUS、GITHUB_RUN_ID
set -euo pipefail

case "${RESULT:-}" in
  stopped) title="本番の反映に失敗し、公開を止めました"; state="起動した版を確かめられなかったので、止めました。いまは公開していません。" ;;
  unchanged) title="本番の反映を、始める前に止めました"; state="公開中の版には触れていません。" ;;
  stop-failed) title="至急: 確かめの済んでいない版を止められません"; state="確かめの済んでいない版が動いている恐れがあります。サーバーで止めてください。" ;;
  *) title="本番の反映の結果が分かりません"; state="サーバーから結果が返っていません。何が動いているかを確かめてください。" ;;
esac

if [[ "${PREVIOUS:-}" =~ ^([0-9a-f]{40}):([0-9]+)$ ]]; then
  next="確かめ済みの前の版があります。これを出すなら、CD を次の値で起動し、いつもどおり許可してください。
- sha: ${BASH_REMATCH[1]}
- staging_run_id: ${BASH_REMATCH[2]}"
else
  next="確かめ済みの前の版はありません。直した版をステージングで確かめてから出します。"
fi

gh issue create --repo "$REPO" --assignee "$OWNER" --title "$title" --body "$state

$next

- 出そうとしたコミット: $SHA
- 記録: https://github.com/$REPO/actions/runs/$GITHUB_RUN_ID"
