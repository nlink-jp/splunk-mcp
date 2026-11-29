# splunk-mcp

Splunk の検索を REST API 経由で提供するローカル MCP サーバー。**確定件数と
全件取得の保証**を最優先に設計したデータ分析向けツールです。

[English README is here](README.md)

## なぜ作ったか

Splunk 公式の MCP Server アプリ（Splunk 側にインストールする方式)は、検索を
`exec_mode=oneshot` + 60秒タイムアウトで実行し、SPL に `| head N`（デフォル
ト上限 1000 行）を自動注入します。件数は安定せず、上限到達時は近似値しか返
らず、全件を取得する手段がありません — データ分析には使えず、エージェント
のリトライループの原因にもなります。

splunk-mcp はすべての検索を**非同期 Splunk ジョブ**として実行します（ジョブ
作成 → `DONE` までポーリング → 確定 `resultCount` 取得 → `/results` を
ページング取得）。これにより:

- `total_rows` は常に確定した最終件数 — プレビューや近似値は一切なし
- 大規模な結果を**黙って切らない**: `max_rows` を超えた行はレスポンスから外し、
  外した件数と確定 `total_rows` を添えて返す
- 長時間検索もタイムアウトしない: `run_query` は `wait_timeout` 時に SID を
  返し、ジョブはサーバー側で実行継続
- Splunk 側へのアプリインストール不要 — トークンだけで接続可能

## ツール

| ツール | 用途 |
|---|---|
| `run_query` | SPL を実行し完了まで待機、確定件数 + 結果を返す |
| `start_query` | SPL を非同期実行開始し SID を即返す |
| `check_job` | SID でジョブ状態・件数を確認 |
| `get_results` | 完了ジョブの結果取得（offset/count ページング） |
| `cancel_job` | 実行中ジョブのキャンセル |
| `list_indexes` | 参照可能なインデックス一覧（件数・時間範囲付き） |
| `list_sourcetypes` | インデックス/期間毎の sourcetype 一覧（`\| metadata` 経由） |
| `list_saved_searches` | 保存済みサーチの一覧（SPL・スケジュール付き） |
| `run_saved_search` | 保存済みサーチの実行（アラートアクションは発火しない） |
| `get_usage` | エージェント向けツールリファレンス |

### 結果の返し方

結果はレスポンスで返します。上限は `max_rows`（既定 50,000。呼び出しごとに
指定でき、0 は無制限）。上限で行を落としたときは `truncated`・`omitted_rows`・
確定 `total_rows` を添えます —— 件数の正確さがこのサーバーの product なので、
打ち切られた結果も「全体についての答え」であり続けます。1 回で持ちきれない量は
`get_results` の `offset`/`count` でページングしてください。

**このサーバーは結果をファイルに書きません。** 呼び出し側のコンテキスト窓を
サーバーは知り得ないためで、大きなレスポンスをディスクへ退避するのは
エージェントランタイムの仕事です（gem-agent は自動で行います）。

**引数は厳格に検査されます.** ツールが宣言していない引数を含む呼び出しは
`invalid_arguments` で失敗し、その名前を挙げます（`unknown argument "max_rowz"`。名前は
`details.argument` にも入り、大文字小文字まで正確に照合します）。
とくに `max_rows` で影響が大きく、綴り間違いは設定の既定値へフォールバックした
まま「指定した上限が効いた」ように見えていました —— このサーバーが存在する理由
である「件数を明示する」ことの正反対です。型が違う引数も同様に拒否され、引数の
デコードより前に Splunk へは一切アクセスしないので、拒否された呼び出しは検索
ジョブを開始しません。引数をまったく渡さない呼び出しは従来どおり「引数なし」
として扱われます。

### SPL ガード

書き込み・削除系コマンド（`delete`, `collect`, `mcollect`,
`meventcollect`, `outputlookup`, `outputcsv`, `sendemail`,
`runshellscript`, `script`）はデフォルトで拒否し、構造化エラー
`unsafe_spl` を返します。`[server] allow_commands` で個別に許可できます。
最終的な防衛線は Splunk 側の RBAC です。

## インストール

リリースページからビルド済みバイナリをダウンロードするか、ソースから:

```bash
git clone https://github.com/nlink-jp/splunk-mcp.git
cd splunk-mcp
make build
# バイナリ: dist/splunk-mcp
```

## 設定

**1 サーバーインスタンス = 1 接続先。** 複数の Splunk に接続する場合は
接続先ごとに config ファイルを作り、別名で複数登録します:

```json
{
  "mcpServers": {
    "splunk-prod": { "command": "splunk-mcp", "args": ["--config", "/path/to/prod.toml"] },
    "splunk-dev":  { "command": "splunk-mcp", "args": ["--config", "/path/to/dev.toml"] }
  }
}
```

[config.example.toml](config.example.toml) を
`~/.config/splunk-mcp/config.toml`（デフォルトパス）にコピーして設定:

```toml
[splunk]
host  = "https://your-splunk.example.com:8089"
token = "your-token"
# insecure = false          # 自己署名証明書の場合
# prepend  = "pipe-only"    # auto | pipe-only | off（splunk-cli と同じ3モード）

[server]
# max_rows = 50000
# job_ttl              = "10m"
# allow_commands       = []
```

```bash
chmod 600 ~/.config/splunk-mcp/config.toml
```

config の解決順: `--config` フラグ → `$SPLUNK_MCP_CONFIG` →
`~/.config/splunk-mcp/config.toml` → `./config.toml`。接続設定は環境変数
（`SPLUNK_HOST`, `SPLUNK_TOKEN`, `SPLUNK_USER`, `SPLUNK_PASSWORD`,
`SPLUNK_APP`）がファイルより優先されます — splunk-cli と同じ変数名なので
認証情報を共用できます。設定ファイルにある知らないキー（打ち間違いなど）は
黙って無視せず、そのキー名を示してエラーにします。

## 使い方

```bash
splunk-mcp                    # stdio で MCP サービス開始（デフォルト）
splunk-mcp serve --config /path/to/prod.toml
splunk-mcp --version
```

エージェントの典型的なワークフロー:

- **まず探索** — `list_indexes` → `list_sourcetypes` でデータ構造を把握して
  から SPL を書く。
- **クイック分析** — `run_query` に SPL を渡す。`wait_seconds`（デフォルト
  300 秒）以内に完了すれば確定件数付きで結果が返る。
- **長時間検索** — `start_query` → `check_job` をポーリング → `get_results`。
- **大規模結果** — コンテキストに収まるなら `max_rows` を引き上げ、収まらない
  なら `get_results` の `offset`/`count` でページング。黙って落ちることはない。
- **保存済みサーチ** — `list_saved_searches` → `run_saved_search`（時間窓の
  上書き可。アラートアクションは常に抑止）。

## 運用メモ

- 完了ジョブは TTL 経過で消える（Splunk デフォルトは数分。`[server]
  job_ttl` で延長可）。期限切れ SID は `job_not_found` を返す。
- Splunk はロール毎に同時実行サーチ数を制限している。大量並列より
  `start_query` の逐次バッチを推奨。
- ツールエラーは構造化 JSON `{code, message, details}`。エラー回復表は
  `get_usage` を参照。
- クライアントが呼び出しを取り消すと、待つのをやめる。サーチを始める前に
  取り消した呼び出しは、サーチを始めない。すでに始めたサーチは、
  `wait_timeout` のときと同じく Splunk で動き続ける（止めるのは `cancel_job`）。
- MCP の新旧両方の時代: 2026-07-28 版（`server/discover` で探るクライアント）
  と、それより前の `initialize` の握手（2025-11-25・2025-06-18・2024-11-05）
  を、組織の共通モジュール [nlink-jp/mcp](https://github.com/nlink-jp/mcp)
  で話す。パイプで流し込んだ要求には、入力の終わりで終了する前にすべて答える。
  （[ADR-0001](docs/ja/adr/0001-mcp-through-nlink-jp-mcp.ja.md)）

## 開発

```bash
make test              # go test ./...（ユニットテスト、外部依存なし）
make vet               # go vet ./...
make check             # vet + test + build
make build             # dist/splunk-mcp に出力
make integration-test  # Splunk コンテナ（Podman）を起動して実機 E2E テスト
make splunk-down       # Splunk テストコンテナの停止・削除
```

統合テストは実際の `splunk/splunk:9.4` コンテナに対してフルライフサイクル
（確定件数・`max_rows` によるキャップとその計上・非同期フロー）を検証します。詳細は
[BUILD.md](BUILD.md) を参照。

## ライセンス

MIT — [LICENSE](LICENSE) を参照。
