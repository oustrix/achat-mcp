// Package mcp exposes the read-only chat tools over the Model Context Protocol.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/oustrix/achat-mcp/internal/config"
	"github.com/oustrix/achat-mcp/internal/express"
)

// Version is reported to MCP clients.
const Version = "0.1.0"

// Options configure the server.
type Options struct {
	// Readers hands out the reader for each call (see Memo).
	Readers Builder
	Auth    Auth
	// Location reads dates in since; nil means time.Local.
	Location *time.Location
	// Now is the current time; nil means time.Now.
	Now func() time.Time
	// CallTimeout bounds a reading tool call; zero means DefaultCallTimeout.
	CallTimeout time.Duration
	// OwnCallTimeout bounds my_messages; zero means DefaultOwnCallTimeout.
	OwnCallTimeout time.Duration
}

// Default tool call timeouts: a server that stops answering must not hold
// the socket slot (see cts.Dialer) for every later call.
const (
	DefaultCallTimeout    = 2 * time.Minute
	DefaultOwnCallTimeout = 10 * time.Minute
)

// maxOwnDays bounds my_messages: it reads every active chat's history back to
// since. The jsonschema tag of OwnInput.Since repeats it.
const maxOwnDays = 30

// OwnInput is the my_messages input.
type OwnInput struct {
	Since string `json:"since" jsonschema:"start of the period, at most 30 days ago: ISO time or YYYY-MM-DD (local midnight)"`
	Chat  string `json:"chat,omitempty" jsonschema:"only this chat (chat_id or a unique part of its name) and its threads"`
}

// OwnOutput is the user's own messages across chats, oldest first.
type OwnOutput struct {
	Since      string            `json:"since"`
	Count      int               `json:"count"`
	Scanned    int               `json:"chats_scanned"`
	Incomplete []string          `json:"incomplete,omitempty"`
	Messages   []express.OwnItem `json:"messages"`
}

// ChatsOutput is a list of chats.
type ChatsOutput struct {
	Count int            `json:"count"`
	Chats []express.Chat `json:"chats"`
}

// FindInput is the chats_find input.
type FindInput struct {
	Query string `json:"query" jsonschema:"part of the chat name, case-insensitive"`
}

// MessagesInput is the messages_list input.
type MessagesInput struct {
	Chat            string `json:"chat" jsonschema:"chat_id or a unique part of the chat name"`
	Limit           int    `json:"limit,omitempty" jsonschema:"events to read, 1-200; default 20, or 200 with since"`
	Since           string `json:"since,omitempty" jsonschema:"drop older messages: ISO time or YYYY-MM-DD (local midnight)"`
	BeforeMessageID string `json:"before_message_id,omitempty" jsonschema:"read older messages, before this sync_id"`
}

// MessagesOutput is a chronological window of a chat.
type MessagesOutput struct {
	ChatID   string         `json:"chat_id"`
	Chat     string         `json:"chat"`
	Count    int            `json:"count"`
	HasMore  bool           `json:"has_more"`
	Messages []express.Item `json:"messages"`
}

// ThreadInput is the thread_read input.
type ThreadInput struct {
	MessageID string `json:"message_id" jsonschema:"sync_id of the message that started the thread"`
	Limit     int    `json:"limit,omitempty" jsonschema:"events to read, 1-200; default 50"`
}

// ThreadOutput is a chronological window of a thread.
type ThreadOutput struct {
	ThreadID string         `json:"thread_id"`
	Count    int            `json:"count"`
	HasMore  bool           `json:"has_more"`
	Messages []express.Item `json:"messages"`
}

// StatusOutput reports the login state.
type StatusOutput struct {
	LoggedIn       bool   `json:"logged_in"`
	UserHUID       string `json:"user_huid,omitempty"`
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
	Error          string `json:"error,omitempty"`
}

// NewServer builds the MCP server with the read-only tools.
func NewServer(opts Options) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "achat-mcp", Version: Version}, nil)
	t := tools{opts: opts}

	mcp.AddTool(s, readOnly("chats_list",
		"List the user's chats (direct messages, groups, channels) with their chat_id."), t.chatsList)
	mcp.AddTool(s, readOnly("chats_find",
		"Find chats whose name contains the query; returns their chat_id."), t.chatsFind)
	mcp.AddTool(s, readOnly("messages_list",
		"Read a chat's decrypted messages in chronological order. "+
			"Page back with before_message_id (the oldest sync_id seen) while has_more is true."), t.messagesList)
	mcp.AddTool(s, readOnly("thread_read",
		"Read a thread: pass the sync_id of the message that started it (thread_started is true)."), t.threadRead)
	mcp.AddTool(s, readOnly("my_messages", fmt.Sprintf(
		"List the user's own messages since a moment (at most %d days ago) across all chats and threads, "+
			"or in one chat, oldest first, each with its chat. Chats not read to the end are listed in incomplete.",
		maxOwnDays)), t.myMessages)
	mcp.AddTool(s, readOnly("status",
		"Check the login: user and access token expiry."), t.status)

	return s
}

func readOnly(name, description string) *mcp.Tool {
	openWorld := true

	return &mcp.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &openWorld},
	}
}

type tools struct {
	opts Options
}

func (t tools) reader(ctx context.Context) (Reader, error) {
	r, err := t.opts.Readers.Build(ctx)
	if err != nil {
		return nil, explain(err)
	}

	return r, nil
}

func (t tools) chatsList(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ChatsOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, t.timeout(t.opts.CallTimeout, DefaultCallTimeout))
	defer cancel()

	r, err := t.reader(ctx)
	if err != nil {
		return nil, ChatsOutput{}, err
	}

	chats, err := r.Chats(ctx)
	if err != nil {
		return nil, ChatsOutput{}, explain(err)
	}

	return nil, ChatsOutput{Count: len(chats), Chats: nonNil(chats)}, nil
}

func (t tools) chatsFind(ctx context.Context, _ *mcp.CallToolRequest, in FindInput) (*mcp.CallToolResult, ChatsOutput, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, ChatsOutput{}, errors.New("query is required")
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout(t.opts.CallTimeout, DefaultCallTimeout))
	defer cancel()

	r, err := t.reader(ctx)
	if err != nil {
		return nil, ChatsOutput{}, err
	}

	chats, err := r.FindChats(ctx, query)
	if err != nil {
		return nil, ChatsOutput{}, explain(err)
	}

	return nil, ChatsOutput{Count: len(chats), Chats: nonNil(chats)}, nil
}

func (t tools) messagesList(ctx context.Context, _ *mcp.CallToolRequest, in MessagesInput) (*mcp.CallToolResult, MessagesOutput, error) {
	query := strings.TrimSpace(in.Chat)
	if query == "" {
		return nil, MessagesOutput{}, errors.New("chat is required: a chat_id or a unique part of the chat name")
	}

	opts := express.MessagesOptions{Limit: in.Limit, BeforeID: strings.TrimSpace(in.BeforeMessageID)}

	if in.Since != "" {
		since, err := t.parseSince(in.Since)
		if err != nil {
			return nil, MessagesOutput{}, err
		}

		opts.Since = since
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout(t.opts.CallTimeout, DefaultCallTimeout))
	defer cancel()

	r, err := t.reader(ctx)
	if err != nil {
		return nil, MessagesOutput{}, err
	}

	chat, err := r.ResolveChat(ctx, query)
	if err != nil {
		return nil, MessagesOutput{}, explain(err)
	}

	page, err := r.Messages(ctx, chat.ID, opts)
	if err != nil {
		return nil, MessagesOutput{}, explain(err)
	}

	return nil, MessagesOutput{
		ChatID: chat.ID, Chat: chat.Name, Count: page.Count, HasMore: page.HasMore, Messages: nonNil(page.Messages),
	}, nil
}

func (t tools) threadRead(ctx context.Context, _ *mcp.CallToolRequest, in ThreadInput) (*mcp.CallToolResult, ThreadOutput, error) {
	id := strings.TrimSpace(in.MessageID)
	if id == "" {
		return nil, ThreadOutput{}, errors.New("message_id is required: the sync_id of the message that started the thread")
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout(t.opts.CallTimeout, DefaultCallTimeout))
	defer cancel()

	r, err := t.reader(ctx)
	if err != nil {
		return nil, ThreadOutput{}, err
	}

	page, err := r.Thread(ctx, id, in.Limit)
	if err != nil {
		return nil, ThreadOutput{}, explain(err)
	}

	return nil, ThreadOutput{ThreadID: id, Count: page.Count, HasMore: page.HasMore, Messages: nonNil(page.Messages)}, nil
}

func (t tools) myMessages(ctx context.Context, _ *mcp.CallToolRequest, in OwnInput) (*mcp.CallToolResult, OwnOutput, error) {
	if strings.TrimSpace(in.Since) == "" {
		return nil, OwnOutput{}, fmt.Errorf("since is required: an ISO time or YYYY-MM-DD, at most %d days ago", maxOwnDays)
	}

	since, err := t.parseSince(in.Since)
	if err != nil {
		return nil, OwnOutput{}, err
	}

	// The bound is local midnight maxOwnDays ago, so that date itself is allowed.
	y, m, d := t.now().In(t.location()).AddDate(0, 0, -maxOwnDays).Date()
	if since.Before(time.Date(y, m, d, 0, 0, 0, 0, t.location())) {
		return nil, OwnOutput{}, fmt.Errorf(
			"since: the period is limited to %d days; read older history per chat with messages_list", maxOwnDays)
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout(t.opts.OwnCallTimeout, DefaultOwnCallTimeout))
	defer cancel()

	r, err := t.reader(ctx)
	if err != nil {
		return nil, OwnOutput{}, err
	}

	res, err := r.OwnMessages(ctx, express.OwnOptions{Since: since, Chat: strings.TrimSpace(in.Chat)})
	if err != nil {
		return nil, OwnOutput{}, explain(err)
	}

	return nil, OwnOutput{
		Since:      since.In(t.location()).Format(time.RFC3339),
		Count:      len(res.Messages),
		Scanned:    res.Scanned,
		Incomplete: res.Incomplete,
		Messages:   nonNil(res.Messages),
	}, nil
}

func (t tools) status(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, StatusOutput, error) {
	creds, err := t.opts.Auth.Credentials(ctx)
	if err != nil {
		return nil, StatusOutput{Error: explain(err).Error()}, nil
	}

	out := StatusOutput{LoggedIn: true, UserHUID: creds.UserHUID}
	if !creds.TokenExpiresAt.IsZero() {
		out.TokenExpiresAt = creds.TokenExpiresAt.In(t.location()).Format(time.RFC3339)
	}

	return nil, out, nil
}

// parseSince reads since in the server's location.
func (t tools) parseSince(raw string) (time.Time, error) {
	since, err := express.ParseSince(strings.TrimSpace(raw), t.location())
	if err != nil {
		return time.Time{}, fmt.Errorf("since: want an ISO time or YYYY-MM-DD: %w", err)
	}

	return since, nil
}

// timeout picks the configured bound, or the default when it is zero.
func (t tools) timeout(configured, fallback time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}

	return fallback
}

func (t tools) now() time.Time {
	if t.opts.Now != nil {
		return t.opts.Now()
	}

	return time.Now()
}

func (t tools) location() *time.Location {
	if t.opts.Location != nil {
		return t.opts.Location
	}

	return time.Local
}

// nonNil keeps empty lists as [] in the output, not null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}

	return s
}

// explain adds what to do about errors the user can fix.
func explain(err error) error {
	if errors.Is(err, config.ErrNotLoggedIn) {
		return fmt.Errorf("%w: run `achat-mcp login` in a terminal and scan the QR code", err)
	}

	return err
}
