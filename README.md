# achat-mcp

Read-only MCP server for the eXpress messenger: lists chats and reads decrypted
messages and threads. It never sends anything, never creates chats and never
publishes keys.

## Build

    go build -o ~/bin/achat-mcp ./cmd/achat-mcp

## Log in

Run in a regular terminal and scan the QR code with the mobile app:

    achat-mcp login

Credentials are stored in `$ACHAT_STATE_DIR` (default: the user config dir,
`achat-mcp/credentials.json`, mode 0600). Check the whole read path with:

    achat-mcp probe

## Connect an MCP client

The client starts `achat-mcp serve` and talks to it over stdio, e.g. for
Claude Code:

    claude mcp add achat -- ~/bin/achat-mcp serve

## Tools

| Tool            | What it does                                                     |
|-----------------|------------------------------------------------------------------|
| `chats_list`    | chats (dm, group, channel, notes) with `chat_id`                  |
| `chats_find`    | chats whose name contains `query`                                |
| `messages_list` | a chat's messages: `chat`, `limit`, `since`, `before_message_id` |
| `thread_read`   | a thread by the `message_id` of its first message                |
| `my_messages`   | your own messages since a moment (≤ 30 days), across chats or in `chat` |
| `status`        | login state and token expiry                                     |

## Configuration

| Variable                    | Default                    |
|-----------------------------|----------------------------|
| `ACHAT_HOST`                | built-in CTS host          |
| `ACHAT_ETS_HOST`            | `ets.<domain of the host>` |
| `ACHAT_PLATFORM_PACKAGE_ID` | built-in package id        |
| `ACHAT_LOCALE`              | `ru`                       |
| `ACHAT_STATE_DIR`           | `<user config dir>/achat-mcp` |

Logs go to stderr; stdout carries only the MCP protocol.
