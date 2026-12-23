---
trigger: always_on
description: Automatically run dev deploy after completing implementation and passing tests
---

# 実装完了後の自動 dev deploy

- Go バックエンドまたは Web フロントエンドの実装・バグ修正が完了し、必須のテスト・ビルド（`go test -race ./...`、`npm --prefix web run build`、UI 変更時は Playwright E2E テスト）がすべてパスしたら、ユーザーへ完了報告を行う前に `./deploy/kubernetes/dev-deploy.sh` を実行して dev 環境へデプロイする。
- ドキュメント・コメントのみの変更など実行時挙動に影響しない場合や、ユーザーが明示的にデプロイ不要と指示した場合はスキップしてよい。
- デプロイ結果（URL・バージョン・Pod 状態、または失敗時のエラー内容）を完了報告に含める。
