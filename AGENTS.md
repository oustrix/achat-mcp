# achat-mcp

Read-only MCP server (stdio) for the eXpress messenger. Protocol and crypto live in the code
(`internal/crypto`, `internal/auth`, `internal/ws`, `internal/express`); the spec it follows is the
unofficial TS client https://github.com/IH8E/express-cli (a reference, not a dependency).

## Commands
- `go test ./... -count=1 -race` — all suites (Ginkgo); focus: `go test ./internal/x -ginkgo.focus="..."`
- `golangci-lint run ./...` and `gofmt -l .` — must be clean before commit
- `go generate ./...` — regenerate gomock mocks (`mockgen` lives in `~/go/bin`, may not be on PATH)
- `go build -o ~/bin/achat-mcp ./cmd/achat-mcp` — binary that MCP clients start as `achat-mcp serve`

## Hard rules
- Never write to the server: no sending, no creating chats, no read marks, no reactions.
- Never mint or publish cts/rts keys to KDC; keys come only from QR `registration_data`.
  An account has one cts key shared by all its devices: a new one displaces it and breaks
  decryption on every device. Missing keys in `registration_data` must fail before any write.
  (The reference client's guard is unsafe: on a network error it mints a new key.)
- stdout carries only MCP frames; every log goes to stderr.
- Never print secrets; when checking credentials report only which fields are set.
- Errors must not quote response bodies of successful requests: they may carry tokens or keys.
- Every request goes through `netx.Direct`: MCP clients start the server with `HTTP(S)_PROXY`
  set, and that proxy can time out the TLS handshake to the messenger.
- No corporate information in the repo (except the approved name, CTS host and package id defaults);
  grep the staged diff for company terms before each commit.
- Push only when the user asks (origin is GitHub; never any corporate git host).

## Live server
- `login`, `probe`, `serve` against the real account are run by the user, not by the agent.
- Give them the command for a regular terminal: `!` buffers output, so the QR code never shows.

## Tests
- Ginkgo v2 + Gomega, external `_test` package, Russian descriptions, one `It` per behavior, no table tests.
- Mock dependencies only with generated gomock mocks; httptest servers only at network boundaries.
- TDD: watch the spec fail first; then break the code on purpose and confirm the spec catches it.
- Check that a mutation actually applied and compiles before trusting a green run; perl/sed escaping fails silently.
- Suites that wait on sockets or contexts set a 30s suite timeout: a hang must fail, not block the run.
- Assert in the `It` body, not inside a mock's `DoAndReturn`: there it panics from a server goroutine.

## Decisions already made
- Login is QR only. The desktop client keeps no cts private key on disk, and the bot API
  has no endpoint for a user's history: both were checked and ruled out.
- Out of scope for now: any writing, a live message stream, attachment contents
  (they need libsodium secretstream).

## Protocol gotchas
- The server keeps one socket per key id: `cts.Dialer` holds one socket at a time; never Dial while holding one.
- Chat types `global`/`voex_call` answer "unmatched topic"; they are filtered out of the chat list.
- A refused `subscribe_to_chat_activities` is non-fatal; history is still served.
- A thread id is the sync_id of its root message; read it like a chat.
- `thread_list` returns at most 200 entries; a full page is reported as incomplete.
- A history `payload` is a sealed string or, for service and unencrypted events, an object.
- Read chats over the socket (`chat_list`); REST `open_chats_list` returns `[]`.
- Pushed `message_new` events come with `key: null`; fetch them again via `events_history`.
- Unverified: whether our socket disconnects the desktop client (they share the key id).

## Review
- `.revmux/profile.md` is the review profile for revmux; its archive `.revmux/tasks/` is gitignored.
- Codex is not installed here: use the `claude-only` revmux profile.
