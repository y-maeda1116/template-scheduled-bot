# Scheduled Bot Template

GitHub Actions で定期実行する bot のテンプレートです（Go、外部ライブラリなし）。「何かを取得して、新しいものがあれば通知し、通知済みを記録する」形を最初から用意しています。

サンプルは、GitHub リポジトリの新しいリリースを Discord に通知します。セキュリティ検査は [security-base](https://github.com/y-maeda1116/security-base) の再利用ワークフローを使います。

## このテンプレートが防ぐ事故

定期実行の bot で実際に起きた不具合を、最初から避ける作りにしています。

| 事故 | 対策 |
|---|---|
| 定期実行が何日も失敗していたのに気づかない | 失敗したら通知先に知らせます（`run.yml` の Notify failure） |
| 取得先の仕様変更やアクセス拒否で 0 件になり、黙って通知が止まる | 0 件は失敗として扱います。403 などの応答もエラーにします |
| 初回の実行で、過去の全件が通知される | 初回は記録するだけで通知しません |
| 同じ通知が二重に届く | 通知に成功した項目だけを記録し、途中で失敗しても送れた分は保存します。実行は 1 つずつ順番に動かします |
| 取得元の不具合で大量の通知が流れる | 1 回の実行で送る件数に上限があります（超えた分は次回） |
| 状態ファイルが壊れて、全件を通知し直す | 壊れたファイルは上書きせず、エラーで止まります。書き込みは一時ファイル経由で行います |
| Webhook の URL がログに出る | エラーやログには、接続先のホスト名までしか出しません |
| 取得した文字列の `@everyone` で全員に通知が飛ぶ | メンションを無効にして送ります |
| 通信が固まって、ジョブが動き続ける | 通信ごとのタイムアウトと、実行全体の制限時間があります |

## 構成

```
.
├── cmd/bot/main.go           # 入口。設定の確認、実行、状態の保存
├── internal/
│   ├── bot/                  # 1 回分の流れ (取得 → 新着の判定 → 通知 → 記録)
│   ├── source/               # 監視対象の取得 (サンプル: GitHub のリリース)
│   ├── notify/               # 通知 (サンプル: Discord の Webhook)
│   ├── state/                # 通知済みの記録 (JSON ファイル)
│   └── httpx/                # HTTP クライアント (タイムアウト・再試行・サイズ上限)
├── data/state.json           # 通知済みの記録。定期実行がコミットする (初回の実行で作られる)
└── .github/workflows/
    ├── run.yml               # 定期実行
    ├── ci.yml                # フォーマット / vet / テスト / ビルド / dry-run + ワークフロー検査
    ├── security.yml          # → security-base (govulncheck, golangci-lint, Trivy, Gitleaks)。週次でも実行
    ├── codeql.yml
    └── scorecard.yml
```

## 使い方

Go 1.27 以上が必要です。

```bash
go test ./...

# 通知も記録もせず、送る内容を表示する
go run ./cmd/bot -dry-run

# 実際に通知する
DISCORD_WEBHOOK_URL=https://discord.com/api/webhooks/... go run ./cmd/bot
```

| 指定 | 内容 |
|---|---|
| `DISCORD_WEBHOOK_URL`（環境変数） | 通知先の Webhook。`-dry-run` 以外では必須 |
| `-repo` / `WATCH_REPO` | 監視するリポジトリ（`owner/name`）。省略時は `cli/cli` |
| `GITHUB_TOKEN`（環境変数） | 任意。GitHub API の回数制限を緩めます |
| `-state` | 状態ファイルの場所。省略時は `data/state.json` |
| `-max-notify` | 1 回の実行で送る通知の上限。省略時は 5 |
| `-dry-run` | 通知も記録もせず、送る内容を標準出力に出します |

終了コードは、成功が 0、実行時の失敗が 1、設定の誤りが 2 です。

## このテンプレートから作ったら

1. **モジュール名を置き換える:** `go.mod` と import の `github.com/y-maeda1116/template-scheduled-bot`、`cmd/bot/main.go` の `userAgent`
2. **Secret と Variable を設定する:** Settings → Secrets and variables → Actions
   - Secret `DISCORD_WEBHOOK_URL`
   - Variable `WATCH_REPO`（サンプルのまま使う場合）
3. **実行間隔を決める:** `run.yml` の `cron`（時刻は UTC です）
4. **監視対象を置き換える:** `internal/source` を書き換えて `[]Item` を返すようにします。`ID` には、取得のたびに変わらない値を使ってください
5. **動作を確かめる:** Actions → Run → Run workflow で、`dry-run` にチェックを入れて実行します
6. **`SECURITY.md`** の報告フォームの URL をリポジトリ名に合わせる

## 定期実行の注意

- **実行時刻はずれます。** GitHub Actions の定期実行は、混雑時に数分から数十分遅れたり、実行されなかったりします。時刻ちょうどに動く前提の処理は書かないでください。
- **60 日で止まります。** 公開リポジトリでは、60 日間リポジトリに動きがないと定期実行が自動で無効になります。無効になると GitHub からメールが届くので、Actions の画面で有効に戻してください。
- **Web ページを取得する場合:** GitHub のランナーからのアクセスを拒否するサイトがあります（403 が返ります）。API や RSS があれば、そちらを使ってください。
- **状態のコミット:** `data/state.json` は `main` に直接 push します。`main` への push を PR 必須にしているリポジトリでは、このワークフローが push できません。

## ライセンス

MIT
