# achat-mcp — review profile

## What it is
- Go MCP server (stdio) that only READS chats, messages and threads of a user's
  eXpress messenger account; `achat-mcp serve|login|probe`.
- Layers: `crypto` (nacl box/secretbox, XChaCha20-Poly1305, ed25519) → `config`
  (env, creds file 0600) → `auth` (QR login, token refresh) → `ws` (Phoenix socket)
  → `cts` (REST/socket adapters with one refresh-retry) → `express` (decrypt,
  history, chats, threads, own messages) → `mcp` (tools) → `cmd`.
- Single user, runs locally, talks to one production messenger server.

## What a real failure looks like (critical/major)
- Any write to the server: sending, creating chats, marking read, reacting.
- Minting or publishing a cts or rts key to KDC, or any path that could do so
  (e.g. on a network error). Keys come only from the QR `registration_data`.
- Secrets (tokens, private keys, message text in logs) reaching stdout/stderr
  logs, error messages returned to the model, or files other than the 0600 creds.
- Anything on stdout other than MCP protocol frames.
- Silent data loss in reading: dropped messages, wrong order, a has_more/paging
  edge that hides history, wrong chat/thread attribution, decrypt with the wrong key.
- Load on the server out of proportion (unbounded paging, socket storms).

## Reporting bar
- Report behavior bugs and safety issues; skip style nits the linter covers
  (golangci-lint runs clean, gofmt enforced).
- Untested live-protocol assumptions are worth an open question, not a defect.

## Deliberate conventions (do not flag)
- Tests: Ginkgo v2 + Gomega, external `_test` packages, Russian descriptions,
  one `It` per behavior, no table tests, no testify. Dependencies mocked only with
  gomock-generated mocks (`mocks/`); httptest servers only at network boundaries.
- Short-lived sockets per read (the server keeps one socket per key id).
- A refused `subscribe_to_chat_activities` is ignored on purpose.
- Unreadable chat types (`global`, `voex_call`) are dropped from the list.
- No corporate information in the repo; the CTS host and package id defaults
  are approved exceptions.
- Go 1.27 (`errors.AsType`, range-over-int are fine).
