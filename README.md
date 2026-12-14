# achat-mcp

A read-only [MCP](https://modelcontextprotocol.io) server for the eXpress messenger.
It lets an AI assistant list your chats and read decrypted messages and threads.

It never writes anything: no sending, no new chats, no read marks, no reactions,
and it never creates or publishes encryption keys.

## Install

    go install github.com/oustrix/achat-mcp/cmd/achat-mcp@latest

## Log in

Run this in a regular terminal and scan the QR code with the mobile app:

    achat-mcp login

The device keys and tokens are saved to `<user config dir>/achat-mcp/credentials.json`
with mode 0600. `achat-mcp probe` checks the whole read path and prints only counts.

## Connect an MCP client

The client starts `achat-mcp serve` and talks to it over stdio. For Claude Code:

    claude mcp add achat -- achat-mcp serve

## Tools

| Tool            | What it does                                                          |
|-----------------|-----------------------------------------------------------------------|
| `chats_list`    | your chats (direct, group, channel, notes) with their `chat_id`       |
| `chats_find`    | chats whose name contains `query`                                     |
| `messages_list` | a chat's messages, oldest first: `chat`, `limit`, `since`, `before_message_id` |
| `thread_read`   | a thread by the `message_id` of the message that started it           |
| `my_messages`   | your own messages since a moment (at most 30 days), across all chats or in `chat` |
| `status`        | login state and token expiry                                          |

## Notes

- Requests go directly to the server and ignore `HTTP(S)_PROXY`.
- Reading tool calls time out after 2 minutes (`my_messages` after 10).
- The server keeps one socket per device key, so reads are done one at a time.
- Logs go to stderr; stdout carries only the MCP protocol.

## Configuration

| Variable                    | Default                        |
|-----------------------------|--------------------------------|
| `ACHAT_HOST`                | built-in CTS host              |
| `ACHAT_ETS_HOST`            | `ets.<domain of the host>`     |
| `ACHAT_PLATFORM_PACKAGE_ID` | built-in package id            |
| `ACHAT_LOCALE`              | `ru`                           |
| `ACHAT_STATE_DIR`           | `<user config dir>/achat-mcp`  |

## Development

    go test ./... -count=1 -race
    golangci-lint run ./...

Design notes and the protocol summary are in `DESIGN.md`; agent guidelines in `AGENTS.md`.
