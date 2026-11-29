# ADR-0001: MCP のプロトコル層を nlink-jp/mcp にする — 新旧両方の時代を話す

| 項目 | 値 |
|-------|-----|
| Status | **Accepted**（2026-11-28） |
| Date | 2026-11-28 |
| Binds | splunk-mcp |
| Decision makers | nlink-jp maintainers |
| Triggered by | 組織 ADR-030（MCP の実装は新旧両方の時代を話し、プロトコル層は nlink-jp/mcp だけから取る）。issue nlink-jp/splunk-mcp#1 |

このリポで最初の ADR である。これまでの決定は RFP（`docs/ja/splunk-mcp-rfp.ja.md`）にあり、やめた結果ファイルの
決定は組織 ADR-021 にある。

## Context

`internal/mcpserver`・`internal/transport`・`internal/jsonrpc` は、data-toolbox-mcp から移植した手書きの stdio MCP
サーバだった。版は固定の 2024-11-05 で、旧方式（`initialize` の握手）だけを話す。そのため、2026-07-28 版の新方式
専用のクライアントからはつながらない。splunk-mcp は家系 C（mcpserver。nlink-jp/mcp の文書 server-migration §1）
に属し、その参照実装は data-toolbox-mcp（同リポの ADR-0013）である。実際の相手の測り直し（2026-11-27、ADR-030 §7）
は asn-lookup の ADR-0001 にある。Claude Code 2.1.311・gem-agent・lagent は、どれも両対応だった。

## Decision

> 決定 1（`mcpserver` の形を残す）・2（transport）・3（`Workers`・`QueueDepth`・ログ）と 4 の信号の項（`signal.NotifyContext`）は、ADR-0002 で置き換えた。サーバは `mcptool.New` と mcptool の `serve.Run` で動き（信号も `serve.Run` が受け持つ）、`internal/mcpserver`・`internal/transport` は消えた。引数は mcptool が読み、引数の誤りは `details.argument` に名前を挙げ、空の値は `invalid_arguments` になる（Splunk の失敗のコードはいまのまま）。選択肢は mcptool の既定とリポのロガーで、値は同じである。

共通の方針（nlink-jp/mcp の `docs/ja/server-migration.ja.md`、v0.3.0）に従う。このリポに当てはまる項目は次のとおり。

1. **外から見える形は変えない（方針 §2）。** `mcpserver.New(name, version, transport, logger)`・`RegisterTool`・
   `Tool`・`ToolHandler`・`RawResult`・`ContentBlock` を残し、足すものは無い。`Serve(ctx)` は、登録順に `AddTool`
   してから `ToolServer.Serve` を呼ぶ。各ハンドラの `(any, error)` は、これまでと同じ形の結果に写す（`RawResult` は
   そのまま、それ以外の値は JSON の text block 1 つ、`*toolerr.Error` はその `{code, message, details}` の JSON の
   isError、ほかの error は文の isError）。instructions は、これまでどおり出さない。
2. **transport（方針 §2）**: `transport.NewStdioTransport(in, out)` は、入出力の入れ物として残す（`In`・`Out`）。
   1 MiB の `bufio.Scanner` と、読み書きの処理は消す。`internal/jsonrpc` は、プロトコル層だけが使っていたので消す。
3. **選択肢（方針 §2）**: `Workers` は 1（呼び出しは 1 つずつ処理していた。同時サーチの枠は Splunk のものである）、
   `QueueDepth` は 256。ログは、リポの `internal/logging` が作る slog をそのまま渡す。ロガーがなければ、`New` は
   Warn 以上を stderr に出す。
4. **変わる振る舞い（方針 §4）**:
   - 未知のツールは -32601 から -32602 になる。`ping` には -32601 ではなく `{}` を返す。
   - initialize の前の `tools/*` は -32602 になる。オブジェクトでない `arguments` も -32602 になる（これまで配列は
     ツールの引数の解釈まで届き、そこで `invalid_arguments` として拒まれていた）。
   - `"id":null` の要求は -32600 になる（これまでは通知として黙っていた）。
   - 1 行の上限は 1 MiB から 16 MiB になる。上限を超えた行は -32600 を返して読み続ける（これまでは止まった）。
     空行には答えなくなる（これまでは -32700）。
   - stdout への書き込みの失敗で止まる（これまではログに出して読み続けた）。
   - ツールの panic には -32603 を返し、サーバは動き続ける（これまではプロセスが終わった）。
   - 版は 2024-11-05 固定から、旧方式の交渉と新方式に変わる。
   - SIGINT・SIGTERM（`signal.NotifyContext`）で、読み取りの途中でもサーバの ctx が取り消される。動いている呼び出しは
     取り消され、`Serve` はモジュールのシャットダウンの猶予（5 秒）のうちに戻る。`Serve` は nil を返すので、呼び出し側の
     `context.Canceled` の見分けを消す。
5. **取り消し（方針 §5）**: `notifications/cancelled` で呼び出しの ctx が取り消される。モジュールは、取り消された
   呼び出しには答えない。サーチを始める前に取り消された呼び出しは、サーチを始めない。すでに始めたサーチは Splunk 側
   では取り消さない。`wait_timeout` のときと同じく動き続け、止めるのは `cancel_job` である（待ち時間が切れたときに
   すでにあった決まりと同じ）。サーチの作成の途中で取り消されると、サーチはできたのに呼び出しが SID を知らない
   ことがありうる。そのサーチは最後まで動き、TTL で消える。
6. **依存**: `github.com/nlink-jp/mcp` を足す。
7. **版**: minor を上げる（v0.5.0）。

## 見つけた不具合（別の fix コミットで直した）

- `run_query`・`run_saved_search`・`list_sourcetypes` がジョブを待っている途中に取り消されると、`job_failed`
  （「context canceled」）で終わっていた。ジョブは失敗しておらず、まだ動いている。取り消しは取り消しとして呼び出しを
  終わらせるようにした（server-migration §5）。直す前に落ちる試験つき。
- ほかの Splunk の API の呼び出し（サーチの開始、保存したサーチの起動、ジョブの状態の読み取り、結果の取得、ジョブの
  取り消し、一覧）も、取り消しを `splunk_api_error`（「…: context canceled」）と報告していた。誤りを `apiError` に通す
  ようにし、取り消しは取り消しのまま残す。試験は、呼び出しの前と、結果を取得している途中（`run_query`・`get_results`）で
  取り消す。どちらも直す前に落ちる。
- `parseArgs` は、宣言していない引数を拒んでいたが、大文字小文字の違う宣言済みの名前（`max_rows` に対する
  `MAX_ROWS`）は受け入れていた。encoding/json が名前を大文字小文字を区別せずに突き合わせるためである（組織 ADR-021
  §4）。これも名前を挙げて拒むようにした。引数を宣言している登録済みの全ツールを回る試験つき。
- `TestMalformedArgumentsAreRefused` は「文字列の欄に数」として `run_query` に `{"query":1}` を送っていた。しかし
  `query` は `run_query` の引数ではない（`spl` である）。そのため、この場合は未知の名前として通り、型については何も
  確かめていなかった。`{"spl":1}` を送るようにした。
- 6 か所（AGENTS.md・Makefile・tools パッケージの説明・試験 3 つ）が、やめた結果ファイルについて「ADR-0004」を
  挙げていた。このリポに ADR は無かった。決定は組織 ADR-021 にあるので、そちらを挙げるようにした。

## Consequences

- 新方式専用のクライアントからもつながる。旧方式のクライアントには、これまでどおり答える。
- 試験はモジュールの `client` で動かす（`internal/mcpserver`・`internal/tools`・`cmd`）。探りのクライアント 3 種の
  組み合わせを足した。BUILD.md の `printf` の手早い確かめは相手の代役として残り、握手を自分で書く。これは ADR-030 §6 の
  除外の求め（issue nlink-jp/.github#2）に名を挙げるが、いまの一覧にはまだ無い。live の試験はツールのハンドラを直接
  呼んでおり、変わらない。

## Alternatives considered

| 案 | 採らない理由 |
|---|---|
| `mcpserver` を消し、ツールを直接モジュールに登録する | ツールと試験の登録の形がすべて変わる。薄い層を残せば、ツールは変わらない |
| 呼び出しが取り消されたら Splunk のジョブも取り消す | 移行を越えた新しい振る舞いであり、`wait_timeout` に残す決まりと食い違う。そのための `cancel_job` がある |

## References

- 組織 ADR-030、ADR-025、ADR-021 §4
- nlink-jp/mcp v0.3.0: `docs/ja/server-migration.ja.md`
- data-toolbox-mcp ADR-0013（家系 C の参照実装）
- asn-lookup ADR-0001（実際の相手の測り直し）
- issue nlink-jp/splunk-mcp#1
