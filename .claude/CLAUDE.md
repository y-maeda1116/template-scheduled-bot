# template-scheduled-bot — プロジェクトルール

GitHub Actions で定期実行する bot のテンプレート（Go、標準ライブラリのみ）。

## 構成の決まり

- `internal/bot` は流れだけを持ち、取得・通知・記録はインターフェース越しに呼ぶ。テストは偽物を差し込んで書く
- 外部との通信は必ず `internal/httpx` の `Client.Do` を通す（タイムアウト・再試行・サイズ上限・URL を伏せたエラーが効く）。`http.Get` などを直接呼ばない
- 外部ライブラリは、標準ライブラリで書けない場合だけ足す

## 壊してはいけない動作

- 取得結果が 0 件のときは失敗にする（`bot.ErrNoItems`）。正常終了にしない
- 初回の実行（状態ファイルが無い）は、記録するだけで通知しない
- 記録は、通知に成功した項目だけに付ける。失敗した回も、送れた分の状態は保存する
- 壊れた状態ファイルは上書きしない
- Webhook の URL をログ・エラー・テストの出力に出さない
- 通知には `allowed_mentions: {parse: []}` を付ける

## 変更したら実行する

```bash
gofmt -l . && go vet ./... && go test -race ./... && go run ./cmd/bot -dry-run
```

## GitHub Actions

- `uses:` はコミット SHA でピン留めする（CI の Workflow Lint が検査する）
- `${{ }}` の値は `run:` に直接書かず、`env:` で渡す
- 共通ワークフロー（`reusable-*.yml`）は security-base のものをタグの SHA で固定して呼ぶ。新しい版が出ると Dependabot が PR を出す
- `.golangci.yml`（`configs/` の写し）・`scripts/apply-security.sh`・`CODEOWNERS` は security-base から同期される。直すときは security-base 側を直す

## コミット規約

Conventional Commits（`feat:` / `fix:` / `refactor:` / `test:` / `docs:` / `chore:` / `ci:`）。
