# ADR-0002: ツールの作法を nlink-jp/mcptool にする

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-29） |
| Date | 2026-11-29 |
| Binds | splunk-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-031（MCP のツールの作法を 1 つのモジュールに置き、サーバは写すのをやめる）。issue nlink-jp/splunk-mcp#2 |

## Context

ADR-0001 で、プロトコル層を nlink-jp/mcp に移した。その上の作法は、data-toolbox-mcp から写したままだった。
- `internal/mcpserver`（`New`・`RegisterTool`・`Tool`・`ToolHandler`・`RawResult`・`ContentBlock`、結果と誤りの写し）
- `internal/transport`（入出力の入れ物）
- `parseArgs`・`argNames`（厳格な引数の読み取り）
- `internal/toolerr` の `Error` 型・`New`・`Newf`・`WithDetails`・`Is`
- 起動の差し替え口（`notifyContext`）
- 探り 3 種と管の上のクライアントの試験

splunk-mcp は家系 C（mcptool の移行の方針の家系 C。参照実装は data-toolbox-mcp の ADR-0014）で、ジョブの管理も work_dir も持たない。

## Decision

mcptool の移行の方針（`docs/ja/migration.ja.md`、v0.1.6 まで）に従う。このリポに当てはまる項目は次のとおり。

1. **ツールの登録（方針 §2.1）**:
   - ツールの記述は `mcptool.Tool`（名前・説明・手で書いたスキーマ。いまの記述と同じ欄）にする。`tools.Register(ms, …)` が、登録順に `mcptool.Add`（引数の構造体のあるツール）・`AddNoArgs`（`list_indexes`・`list_saved_searches`・`get_usage`）で登録する。スキーマはいまのまま閉じている。スキーマと構造体の名前の集合は一致していた（登録が確かめる）。
   - ハンドラは、読み取り済みの引数の構造体を受け取る（`func (d *deps) runQuery(ctx, a runQueryArgs)`）。引数を読まない 3 本は引数を受け取らない。
   - `internal/mcpserver`・`internal/transport` と `parseArgs`・`argNames` は消す。
2. **エラーの型（方針 §1）**: `internal/toolerr` は、コードの定数だけのパッケージになる（`CodeInvalidArguments`・`CodeMissingArgument` は mcptool の定数を指す）。誤りは `mcptool.NewError`・`Errorf`・`With`・`WithDetails` で作る。
3. **ハンドラとエラー（方針 §2.2）**: 引数の誤りのコードは、いまも `invalid_arguments`・`missing_argument` である。名前と、空の値の扱いが変わる。

| 失敗 | いま | これから | details |
|---|---|---|---|
| `spl`・`sid`・`name` が無い・`null` | `missing_argument`（「spl is required」など） | `missing_argument`（mcptool の `missing required argument "…"`） | `argument: <名前>`（いまは無い） |
| `spl`・`sid`・`name` が空 | `missing_argument` | `invalid_arguments`（文はいまのまま） | `argument: <名前>` |
| 負の `max_rows`・`offset`・`count`、形の誤った `index` | `invalid_arguments` | `invalid_arguments`（文はいまのまま） | `argument: <名前>`（いまは無い） |
| 未知の名前・型の誤り | `invalid_arguments`（`invalid arguments: json: unknown field "…"` など） | `invalid_arguments`（mcptool の `unknown argument "…"`・`argument "…" must be …`） | `argument: <名前>`（いまは無い） |
| `unsafe_spl`・Splunk の失敗（`splunk_api_error`・`job_not_found`・`job_not_done`・`job_failed`・`wait_timeout`・`saved_search_not_found`） | いまのまま | いまのまま | いまのまま |
| 結果を書き出せない | JSON-RPC の誤り -32603 | `internal_error`（mcptool） | — |
| コードの無い誤り | コードの無い平文の isError | `internal_error`（mcptool）の JSON | — |

   - 空の値は、ハンドラの中で見つける引数の誤りなので、方針 §2.2 のとおり `invalid_arguments` にする。無い（`null` も）引数だけが `missing_argument` である。
   - `get_usage` は、これまでどおり平文で返す（`mcptool.Text`）。設定から組む文はいまのまま。
4. **起動（方針 §2.3）**: `serve` は `mcptool.New` でサーバを作り、`tools.Register` で登録して、`serve.Run` で動かす（入出力は、試験が差し替える `serveStdin`・`serveStdout`）。信号の試験は `serve.NotifyContext` の差し替え口で行う。ログは、これまでどおりリポの `internal/logging` が作る slog を `mcptool.Options{Logger}` に渡す。mcptool の既定の選択肢（`Workers` 1、`QueueDepth` 256）は、いままでの値と同じである（ADR-0001 の決定 3）。instructions は、これまでどおり出さない。取り消しの扱い（ADR-0001 の決定 5）は変えない。
5. **応答の上限**: `max_rows`・`omitted_rows`・`total_rows` の契約はリポに残し、変えない（方針 §1 の範囲外）。
6. **試験（方針 §5）**:
   - ツールの試験は `tooltest` の上に置く（`openServer` は `tooltest.Open`）。直にハンドラを呼ぶ試験は、引数の構造体を渡す（`argsOf[T]`）。
   - `tooltest.ProbeMatrix` を 1 本と `tooltest.SchemaContract` を 1 本置く（パスを返すツールは無い）。
   - Splunk に届く前の断り 20 通り（必須の欠け・空や空白だけの値・範囲・`index`・`unsafe_spl`）は、MCP の上で答えを全体（コード・文・details）で比べる。引数の名前を書き換えた変異は全て落ちる（10 か所）。未知の名前・大文字小文字の違う名前は、全ツールで答えを全体で比べる。
   - 説明書の回復の表に、返しうる全てのコード（`internal/toolerr` のソースから読む）の行があることを試験で押さえる。
   - `get_usage` が平文で届くこと、`tools/list` が登録の順であること、`serve` が `Workers`・`QueueDepth` を設定しないこと（mcptool の既定のまま）、リポのロガーに mcptool の警告が届くことも押さえる。
   - 移行の前後は `mcpsnap` v0.1.6 で突き合わせる（前の記録は v0.5.0 をタグから組んだもの。設定は閉じた手元のポートを指し、トークンは無い。送る呼び出しは、どれも引数の読み取りで断られ、Splunk への要求は起きない）。
7. **依存**: `github.com/nlink-jp/mcptool` v0.1.5 以上を足す（下限は v0.1.1。ADR-031 §3）。`github.com/nlink-jp/mcp` は v0.4.0 になる（mcptool が求める）。
8. **版**: minor を上げる（v0.6.0）。

## 外から見える変化（mcptool の詳細設計 §5.1 から）

- `<`・`>`・`&` が逃がされずに届く。`\u003c`・`\u003e`・`\u0026` ではなく、そのまま届く。値は同じ。具体的には、結果の行（Splunk の `_raw` などのログの本文。`json.RawMessage` もいままでは逃がされていた）・保存したサーチの SPL（`list_saved_searches` の `search`）・`check_job` の `error_messages`・説明書（`get_usage`。`->` の `>` がいままでは逃がされていた）、誤りの文（Splunk の誤りの本文、呼び出し側の SPL や名前を引用する文、mcptool の `unknown argument "…"`）である。値の JSON は、いままでも 1 行だった。
- 引数の誤りに `details.argument` が入る。空の値は `invalid_arguments` になる。未知の名前・型の誤り・必須の欠けの文言は上の 3 のとおりになる。
- 結果を書き出せないときは、JSON-RPC の誤りではなく `internal_error` の結果になる。コードの無い誤りは、平文ではなく `internal_error` の JSON になる。
- 誤りが重なった呼び出しで、最初に返す誤りが変わりうる（未知 → 必須 → 型の順）。
- 説明書（`get_usage`）の回復の表を、上のコードで書き直し、`internal_error` の行を足す。

これらの変化は 1 つのコミットにまとめる。どれも殻を mcptool に替えたことから生じ、ほかと切り離しては得られない。

## 見つけた不具合（移行で閉じる）

- コードを持たない誤りが、構造化されない平文で返っていた（エラーは構造化するというリポの決まりに反する）。`internal_error` の JSON にした。
- 結果を書き出せないとき、ツールの結果ではなく JSON-RPC の誤りで答えていた。`internal_error` の結果にした（ツールの型が書き出しに失敗しえないので、試験では届かない）。
- 説明書の回復の表を、返しうるコードと突き合わせる試験が無かった。足した。表の `wait_timeout`・`job_failed` の行も、返すツールと運ぶものに合わせて直した。
- 空白だけの `spl` が空の検査を通り、`search` だけのサーチ（既定の索引と期間の全体）を始めていた。空白だけの `spl`・`sid`・`name` を空として断るようにした（「a spl, sid or name of only whitespace is refused」の `fix(tools)` のコミット）。
- `max_rows` で切る結果が、切る前に全ての行を取り寄せていた（12 万行を 5 万行ずつ 3 回取り寄せて 10 行を返した。独立検証が実測）。残す行だけを取り寄せ、`omitted_rows` は `total_rows` と求めた範囲から数えるようにした（利用者の判断で、この版で直す。「a capped result fetches only the rows it keeps」の `fix(tools)` のコミット）。Splunk が数えた行より少なく届けたときは `missing_rows` と note で言い、上限が外した行とは数えない（上限の無いときも黙らない）。多く届いたときは上限で切る。

## Consequences

- `internal/tools` には、ツールとその検査と、応答の打ち切りだけが残る。`internal/toolerr` はコードの一覧だけになる。
- 作法の不具合は mcptool の 1 回の修正で直り、下限を上げれば届く。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `internal/mcpserver` を残し、中で mcptool を呼ぶ | 写しが残る。ADR-031 §6 の検査（`ToolServer` を mcptool の外で作らない）も通らない |
| 空の値を、いまのまま `missing_argument` で返す | 方針 §2.2 では、ハンドラの中で見つける誤り（空文字）は `invalid_arguments` である。無い引数だけを `missing_argument` にすると、呼ぶ側は「渡し忘れ」と「中身の誤り」を分けられる |

## References

- 組織 ADR-031、ADR-030、ADR-021 §4
- nlink-jp/mcptool v0.1.6: `docs/ja/migration.ja.md`、`docs/ja/design.ja.md` §5.1
- ADR-0001、data-toolbox-mcp の ADR-0014
- issue nlink-jp/splunk-mcp#2
