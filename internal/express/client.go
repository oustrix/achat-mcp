package express

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	pathProfiles = "/api/v1/phonebook/cts_profiles/query"
	pathKDCKeys  = "/api/v1/kdc/keys/?ids="

	defaultLimit       = 20
	defaultSinceLimit  = 200
	defaultThreadLimit = 50
	maxLimit           = 200
	threadListLimit    = 200
	replyTextLimit     = 200
	localTimeLayout    = "2006-01-02 15:04:05"
	shortIDLen         = 8
)

var (
	// ErrChatNotFound means no chat matches the query.
	ErrChatNotFound = errors.New("express: chat not found")
	// ErrThreadNotFound means the thread has no events.
	ErrThreadNotFound = errors.New("express: thread not found")
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ChatType is a kind of chat.
type ChatType string

// Chat types.
const (
	ChatDM      ChatType = "dm"
	ChatGroup   ChatType = "group"
	ChatChannel ChatType = "channel"
	ChatNotes   ChatType = "notes"
)

// Chat is one chat of the user.
type Chat struct {
	ID      string   `json:"chat_id"`
	Name    string   `json:"name"`
	Type    ChatType `json:"type"`
	Members int      `json:"members"`
}

// AmbiguousChatError means several chats match the query.
type AmbiguousChatError struct {
	Query   string
	Matches []Chat
}

func (e *AmbiguousChatError) Error() string {
	names := make([]string, 0, len(e.Matches))
	for _, c := range e.Matches {
		names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.ID))
	}

	return fmt.Sprintf("express: %q matches several chats: %s; pass the chat_id", e.Query, strings.Join(names, ", "))
}

// MessagesOptions select a history window.
type MessagesOptions struct {
	// Limit counts events, not messages. Zero means 20, or 200 with Since.
	Limit int
	// BeforeID reads backwards from this message, excluding it.
	BeforeID string
	// Since drops older messages.
	Since time.Time
}

// ItemReply is the quoted message of a reply.
type ItemReply struct {
	MessageID  string `json:"message_id"`
	Sender     string `json:"sender"`
	SenderHUID string `json:"sender_huid"`
	Text       string `json:"text"`
}

// ItemAttachment describes an attached file.
type ItemAttachment struct {
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// Item is a message ready for the reader.
type Item struct {
	SyncID        string          `json:"sync_id"`
	Time          string          `json:"time"`
	LocalTime     string          `json:"local_time"`
	Sender        string          `json:"sender"`
	SenderHUID    string          `json:"sender_huid"`
	Own           bool            `json:"own"`
	Message       string          `json:"message"`
	Mentions      []string        `json:"mentions,omitempty"`
	ReplyTo       *ItemReply      `json:"reply_to,omitempty"`
	ThreadStarted bool            `json:"thread_started,omitempty"`
	ThreadReplies *int            `json:"thread_replies,omitempty"`
	Reactions     string          `json:"reactions,omitempty"`
	Attachment    *ItemAttachment `json:"attachment,omitempty"`
	EditedAt      string          `json:"edited_at,omitempty"`
}

// Page is a chronological window of messages.
type Page struct {
	Count    int    `json:"count"`
	HasMore  bool   `json:"has_more"`
	Messages []Item `json:"messages"`
}

// Client reads chats and messages. It never writes: no messages, no chats.
type Client struct {
	Dialer Dialer
	API    API
	// Keys is our (the account's shared) cts key.
	Keys Keys
	// CTSPublic is the public half of Keys: messages from our other devices
	// are sealed with it.
	CTSPublic []byte
	SelfHUID  string
	// Location renders local times; nil means time.Local.
	Location *time.Location

	mu    sync.Mutex
	names map[string]string // huid → full name
}

type wireChat struct {
	ID          string   `json:"group_chat_id"`
	Name        string   `json:"name"`
	Type        string   `json:"chat_type"`
	Members     int      `json:"members_count"`
	MemberHUIDs []string `json:"member_huids"`
	LastEventAt string   `json:"last_event_inserted_at"`
}

// Chats lists the user's chats; a DM is named after the other person.
func (c *Client) Chats(ctx context.Context) ([]Chat, error) {
	sock, err := c.Dialer.Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer sock.Close() //nolint:errcheck // a read-only socket

	listed, err := c.listChats(ctx, sock)
	if err != nil {
		return nil, err
	}

	chats := make([]Chat, 0, len(listed))
	for _, l := range listed {
		chats = append(chats, l.Chat)
	}

	return chats, nil
}

// listedChat is a chat with the time of its last event (zero when unknown).
type listedChat struct {
	Chat
	lastEvent time.Time
}

func (c *Client) listChats(ctx context.Context, sock Socket) ([]listedChat, error) {
	raw, err := sock.Request(ctx, "system", "chat_list", map[string]any{"since": nil, "request_version": 6})
	if err != nil {
		return nil, fmt.Errorf("express: chat_list: %w", err)
	}

	var resp struct {
		ChatList []wireChat `json:"chat_list"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("express: decode chat_list: %w", err)
	}

	var others []string

	for _, ch := range resp.ChatList {
		if ch.Type == "chat" {
			if other := c.otherMember(ch); other != "" {
				others = append(others, other)
			}
		}
	}

	// Without names the DMs keep the server's name; the list is still useful.
	_ = c.resolveNames(ctx, others)

	chats := make([]listedChat, 0, len(resp.ChatList))

	for _, ch := range resp.ChatList {
		kind, ok := chatTypes[ch.Type]
		if !ok {
			continue
		}

		chat := Chat{ID: ch.ID, Name: ch.Name, Type: kind, Members: ch.Members}

		if ch.Type == "chat" {
			if name, ok := c.knownName(c.otherMember(ch)); ok {
				chat.Name = name
			}
		}

		chats = append(chats, listedChat{Chat: chat, lastEvent: EventTime(ch.LastEventAt)})
	}

	return chats, nil
}

func (c *Client) otherMember(ch wireChat) string {
	for _, h := range ch.MemberHUIDs {
		if h != c.SelfHUID {
			return h
		}
	}

	return ""
}

// chatTypes maps the server's readable chat types to ours. Other types (like
// "global" or "voex_call") hold no messages and answer "unmatched topic".
var chatTypes = map[string]ChatType{
	"chat":       ChatDM,
	"group_chat": ChatGroup,
	"channel":    ChatChannel,
	"notes":      ChatNotes,
}

// FindChats returns chats whose name contains query, case-insensitively.
func (c *Client) FindChats(ctx context.Context, query string) ([]Chat, error) {
	chats, err := c.Chats(ctx)
	if err != nil {
		return nil, err
	}

	return matchName(chats, query), nil
}

func matchName(chats []Chat, query string) []Chat {
	q := strings.ToLower(strings.TrimSpace(query))
	found := []Chat{}

	for _, ch := range chats {
		if strings.Contains(strings.ToLower(ch.Name), q) {
			found = append(found, ch)
		}
	}

	return found
}

// ResolveChat finds one existing chat by chat_id or by a unique part of its
// name. A full UUID that is not in the list is returned as is: it may be a
// thread. Nothing is ever created.
func (c *Client) ResolveChat(ctx context.Context, query string) (Chat, error) {
	chats, err := c.Chats(ctx)
	if err != nil {
		return Chat{}, err
	}

	return resolveChat(chats, query)
}

func resolveChat(chats []Chat, query string) (Chat, error) {
	query = strings.TrimSpace(query)

	if uuidPattern.MatchString(query) {
		for _, ch := range chats {
			if strings.EqualFold(ch.ID, query) {
				return ch, nil
			}
		}

		return Chat{ID: strings.ToLower(query)}, nil
	}

	switch found := matchName(chats, query); len(found) {
	case 0:
		return Chat{}, fmt.Errorf("%w: %q", ErrChatNotFound, query)
	case 1:
		return found[0], nil
	default:
		return Chat{}, &AmbiguousChatError{Query: query, Matches: found}
	}
}

// Messages reads a window of a chat's (or a thread's) history.
func (c *Client) Messages(ctx context.Context, chatID string, opts MessagesOptions) (Page, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultLimit
		if !opts.Since.IsZero() {
			limit = defaultSinceLimit
		}
	}

	return c.read(ctx, chatID, min(limit, maxLimit), opts.BeforeID, opts.Since, true)
}

// Thread reads a thread; its id is the sync_id of the message that started it.
func (c *Client) Thread(ctx context.Context, threadID string, limit int) (Page, error) {
	if limit <= 0 {
		limit = defaultThreadLimit
	}

	page, err := c.read(ctx, threadID, min(limit, maxLimit), "", time.Time{}, false)
	if errors.Is(err, errNoEvents) {
		return Page{}, fmt.Errorf("%w: %s", ErrThreadNotFound, threadID)
	}

	return page, err
}

var errNoEvents = errors.New("express: no events")

func (c *Client) read(ctx context.Context, chatID string, limit int, beforeID string, since time.Time, withThreads bool) (Page, error) {
	sock, err := c.Dialer.Dial(ctx)
	if err != nil {
		return Page{}, err
	}
	defer sock.Close() //nolint:errcheck // a read-only socket

	subscribe(ctx, sock, chatID)

	events, err := historyPage(ctx, sock, chatID, limit, beforeID)
	if err != nil {
		return Page{}, err
	}

	if len(events) == 0 && !withThreads {
		return Page{}, errNoEvents
	}

	info := PageInfo{Full: len(events) >= limit}
	for _, ev := range events {
		if t := EventTime(ev.InsertedAt); !t.IsZero() && (info.Oldest.IsZero() || t.Before(info.Oldest)) {
			info.Oldest = t
		}
	}

	if beforeID != "" {
		events = slices.DeleteFunc(events, func(ev Event) bool { return ev.SyncID == beforeID })
	}

	msgs := c.decrypt(ctx, events)
	msgs, hasMore := SliceHistory(msgs, info, since)

	var replies map[string]int
	if withThreads && slices.ContainsFunc(msgs, func(m Message) bool { return m.ThreadStarted }) {
		// Reply counts are a nicety: a failure leaves them out.
		replies, _ = threadReplies(ctx, sock, chatID)
	}

	items := c.normalize(ctx, msgs, replies)

	return Page{Count: len(items), HasMore: hasMore, Messages: items}, nil
}

// subscribe joins a chat's topic as the web client does before reading. The
// server may refuse with "unmatched topic" and still serve the history: a
// refusal is not fatal.
func subscribe(ctx context.Context, sock Socket, chatID string) {
	_, _ = sock.Request(ctx, "groupchat:"+chatID, "subscribe_to_chat_activities", map[string]any{"group_chat_id": chatID})
}

// historyPage reads up to limit events before beforeID (or the newest), newest first.
func historyPage(ctx context.Context, sock Socket, chatID string, limit int, beforeID string) ([]Event, error) {
	topic := "groupchat:" + chatID

	payload := map[string]any{
		"direction":               "backward",
		"group_chat_id":           chatID,
		"limit":                   limit,
		"skip_non_affecting_rc":   true,
		"skip_to_sync_id_event":   true,
		"last_ignore_messages_at": nil,
	}
	if beforeID != "" {
		payload["sync_id"] = beforeID
	}

	raw, err := sock.Request(ctx, topic, "events_history", payload)
	if err != nil {
		return nil, fmt.Errorf("express: events_history: %w", err)
	}

	var resp struct {
		History []Event `json:"history"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("express: decode events_history: %w", err)
	}

	return resp.History, nil
}

func threadReplies(ctx context.Context, sock Socket, chatID string) (map[string]int, error) {
	threads, err := listThreads(ctx, sock, chatID)
	if err != nil {
		return nil, err
	}

	out := make(map[string]int, len(threads))
	for _, t := range threads {
		out[t.ThreadID] = t.Counter
	}

	return out, nil
}

// decrypt opens the message events; one that fails becomes a placeholder.
func (c *Client) decrypt(ctx context.Context, events []Event) []Message {
	var messageEvents, sealed []Event

	for _, ev := range events {
		if ev.EventType != "message_new" {
			continue
		}

		switch {
		case ev.Payload != "":
			messageEvents = append(messageEvents, ev)
			sealed = append(sealed, ev)
		case ev.PlainPayload != nil:
			messageEvents = append(messageEvents, ev)
		}
	}

	senderKeys := c.senderKeys(ctx, sealed)
	msgs := make([]Message, 0, len(messageEvents))

	for _, ev := range messageEvents {
		var (
			msg Message
			err error
		)

		if ev.PlainPayload != nil {
			msg, err = PlainMessage(ev)
		} else {
			msg, err = DecryptEvent(ev, c.Keys, senderKeys[ev.SenderKeyID])
		}

		if err != nil {
			msg = Message{
				SyncID:     ev.SyncID,
				ChatID:     ev.GroupChatID,
				Sender:     ev.Sender,
				InsertedAt: ev.InsertedAt,
				Body:       "[decrypt failed: " + err.Error() + "]",
			}
		}

		msgs = append(msgs, msg)
	}

	return msgs
}

// senderKeys maps sender key ids to public keys: ours directly, others from KDC.
func (c *Client) senderKeys(ctx context.Context, events []Event) map[string][]byte {
	keys := map[string][]byte{c.Keys.CTSKeyID: c.CTSPublic}

	var ids []string

	for _, ev := range events {
		if _, known := keys[ev.SenderKeyID]; !known && ev.SenderKeyID != "" && !slices.Contains(ids, ev.SenderKeyID) {
			ids = append(ids, ev.SenderKeyID)
		}
	}

	if len(ids) == 0 {
		return keys
	}

	slices.Sort(ids)

	var resp []struct {
		ID   string `json:"id"`
		Body string `json:"body"`
	}

	// Without KDC keys the affected messages show as undecryptable.
	if err := c.API.Get(ctx, pathKDCKeys+strings.Join(ids, ","), &resp); err != nil {
		return keys
	}

	for _, k := range resp {
		if pub, err := base64.StdEncoding.DecodeString(k.Body); err == nil {
			keys[k.ID] = pub
		}
	}

	return keys
}

func (c *Client) normalize(ctx context.Context, msgs []Message, replies map[string]int) []Item {
	var huids []string

	// A quote carries mention tokens with the quoted message's own ids, which
	// only that message maps to huids: when it is on this page, quote its body.
	bodies := make(map[string]string, len(msgs))

	for _, m := range msgs {
		bodies[m.SyncID] = m.Body
		huids = append(huids, m.Sender)
		huids = append(huids, m.Mentions...)

		if m.Reply != nil {
			huids = append(huids, m.Reply.Sender)
		}
	}

	// Unknown names fall back to short huids.
	_ = c.resolveNames(ctx, huids)

	loc := c.Location
	if loc == nil {
		loc = time.Local
	}

	items := make([]Item, 0, len(msgs))

	for _, m := range msgs {
		t := EventTime(m.InsertedAt)
		item := Item{
			SyncID:        m.SyncID,
			Time:          t.UTC().Format(time.RFC3339),
			LocalTime:     t.In(loc).Format(localTimeLayout),
			Sender:        c.nameOf(m.Sender),
			SenderHUID:    m.Sender,
			Own:           c.SelfHUID != "" && m.Sender == c.SelfHUID,
			Message:       c.renderMentions(m.Body),
			Mentions:      m.Mentions,
			ThreadStarted: m.ThreadStarted,
			Reactions:     m.Reactions,
			EditedAt:      m.EditedAt,
		}

		if m.Attachment != nil {
			item.Attachment = &ItemAttachment{FileName: m.Attachment.FileName, MimeType: m.Attachment.MimeType, Size: m.Attachment.Size}
			item.Message = strings.TrimSpace("[file: " + m.Attachment.FileName + "]\n" + item.Message)
		}

		if m.Reply != nil {
			item.ReplyTo = &ItemReply{
				MessageID:  m.Reply.SyncID,
				Sender:     c.nameOf(m.Reply.Sender),
				SenderHUID: m.Reply.Sender,
				Text:       truncate(c.renderMentions(quoted(bodies, *m.Reply)), replyTextLimit),
			}
		}

		if n, ok := replies[m.SyncID]; ok && m.ThreadStarted {
			item.ThreadReplies = &n
		}

		items = append(items, item)
	}

	return items
}

// quoted is the text of a quote: the quoted message's body when it is known.
func quoted(bodies map[string]string, r Reply) string {
	if body, ok := bodies[r.SyncID]; ok {
		return body
	}

	return r.Body
}

func (c *Client) renderMentions(body string) string {
	return mentionToken.ReplaceAllStringFunc(body, func(token string) string {
		return "@" + c.nameOf(mentionToken.FindStringSubmatch(token)[1])
	})
}

func (c *Client) nameOf(huid string) string {
	if huid == AllMentionHUID {
		return "all"
	}

	if name, ok := c.knownName(huid); ok {
		return name
	}

	if len(huid) > shortIDLen {
		return huid[:shortIDLen]
	}

	return huid
}

func (c *Client) knownName(huid string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	name, ok := c.names[huid]

	return name, ok
}

// resolveNames looks up the full names of huids not seen yet.
func (c *Client) resolveNames(ctx context.Context, huids []string) error {
	var unknown []string

	for _, h := range huids {
		if h == "" || h == AllMentionHUID || slices.Contains(unknown, h) {
			continue
		}

		if _, ok := c.knownName(h); !ok {
			unknown = append(unknown, h)
		}
	}

	if len(unknown) == 0 {
		return nil
	}

	slices.Sort(unknown)

	var resp []struct {
		Profiles []struct {
			UserHUID string `json:"user_huid"`
			Name     string `json:"name"`
		} `json:"cts_profiles"`
	}

	if err := c.API.Post(ctx, pathProfiles, map[string]any{"huids": unknown}, &resp); err != nil {
		return fmt.Errorf("express: profiles: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.names == nil {
		c.names = map[string]string{}
	}

	for _, entry := range resp {
		for _, p := range entry.Profiles {
			if p.Name != "" {
				c.names[p.UserHUID] = p.Name
			}
		}
	}

	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n]) + "…"
}
