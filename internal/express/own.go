package express

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// ownMaxPages bounds the history read per chat or thread: 10 pages of 200 events.
const ownMaxPages = 10

// OwnOptions select the user's own messages.
type OwnOptions struct {
	// Since drops older messages; required.
	Since time.Time
	// Chat limits the search to one chat and its threads: a chat_id or a
	// unique part of its name (see ResolveChat). Empty means all chats.
	Chat string
}

// OwnItem is one of the user's messages with where it was written.
type OwnItem struct {
	ChatID string `json:"chat_id"`
	Chat   string `json:"chat"`
	// ThreadID is set for a message written in a thread.
	ThreadID string `json:"thread_id,omitempty"`
	Item
}

// OwnResult is the user's messages across chats, oldest first.
type OwnResult struct {
	Messages []OwnItem
	// Scanned counts the chats and threads read.
	Scanned int
	// Incomplete names the chats and threads that were not read to the end.
	Incomplete []string
}

// ownSource is a chat or a thread to read.
type ownSource struct {
	chat     Chat // the chat, or the chat the thread belongs to
	threadID string
}

// target is the id to read: the thread's, else the chat's.
func (s ownSource) target() string {
	if s.threadID != "" {
		return s.threadID
	}

	return s.chat.ID
}

func (s ownSource) label() string {
	if s.threadID != "" {
		return fmt.Sprintf("thread %s in %s", s.threadID, s.chat.Name)
	}

	return s.chat.Name
}

// OwnMessages collects the user's own messages since opts.Since over one
// socket. Chats and threads with no activity since then are skipped. Own
// messages are sealed with our shared cts key, so no sender keys are fetched.
func (c *Client) OwnMessages(ctx context.Context, opts OwnOptions) (OwnResult, error) {
	sock, err := c.Dialer.Dial(ctx)
	if err != nil {
		return OwnResult{}, err
	}
	defer sock.Close() //nolint:errcheck // a read-only socket

	listed, err := c.listChats(ctx, sock)
	if err != nil {
		return OwnResult{}, err
	}

	byID := make(map[string]Chat, len(listed))
	chats := make([]Chat, 0, len(listed))

	for _, l := range listed {
		byID[l.ID] = l.Chat
		chats = append(chats, l.Chat)
	}

	chatID := ""

	if opts.Chat != "" {
		chat, err := resolveChat(chats, opts.Chat)
		if err != nil {
			return OwnResult{}, err
		}

		// resolveChat lets an unknown UUID through as a possible thread id;
		// here only a listed chat has a history to read.
		if _, ok := byID[chat.ID]; !ok {
			return OwnResult{}, fmt.Errorf("%w: %q", ErrChatNotFound, opts.Chat)
		}

		chatID = chat.ID
	}

	var (
		res     OwnResult
		sources []ownSource
	)

	for _, l := range listed {
		if (chatID == "" || l.ID == chatID) && active(l.lastEvent, opts.Since) {
			sources = append(sources, ownSource{chat: l.Chat})
		}
	}

	threads, err := listThreads(ctx, sock, chatID)

	switch {
	case err != nil:
		res.Incomplete = append(res.Incomplete, "threads (thread_list failed)")
	case len(threads) >= threadListLimit:
		res.Incomplete = append(res.Incomplete,
			fmt.Sprintf("threads (thread_list returned its limit of %d; later threads were not read)", threadListLimit))
	}

	for _, t := range threads {
		if !active(EventTime(t.LastEventAt), opts.Since) {
			continue
		}

		if t.ChatID == "" {
			t.ChatID = chatID
		}

		chat, ok := byID[t.ChatID]
		if !ok {
			chat = Chat{ID: t.ChatID, Name: t.ChatID}
		}

		sources = append(sources, ownSource{chat: chat, threadID: t.ThreadID})
	}

	var (
		events []Event
		where  = map[string]ownSource{} // sync_id → source
	)

	for _, src := range sources {
		found, complete, err := c.ownEvents(ctx, sock, src.target(), opts.Since)
		if ctx.Err() != nil {
			return OwnResult{}, ctx.Err()
		}

		res.Scanned++

		switch {
		case err != nil:
			res.Incomplete = append(res.Incomplete, fmt.Sprintf("%s (%v)", src.label(), err))
		case !complete:
			res.Incomplete = append(res.Incomplete,
				fmt.Sprintf("%s (more than %d events in the period; older ones not read)", src.label(), ownMaxPages*maxLimit))
		}

		for _, ev := range found {
			where[ev.SyncID] = src
		}

		// Pages come newest first: reverse so equal times keep the server's order.
		slices.Reverse(found)
		events = append(events, found...)
	}

	// Sort on the full-precision event time; Item.Time keeps whole seconds only.
	slices.SortStableFunc(events, func(a, b Event) int {
		return EventTime(a.InsertedAt).Compare(EventTime(b.InsertedAt))
	})

	items := c.normalize(ctx, c.decrypt(ctx, events), nil)

	res.Messages = make([]OwnItem, 0, len(items))
	for _, it := range items {
		src := where[it.SyncID]
		res.Messages = append(res.Messages, OwnItem{ChatID: src.chat.ID, Chat: src.chat.Name, ThreadID: src.threadID, Item: it})
	}

	return res, nil
}

// active reports whether something happened at or after since; an unknown
// time counts as active.
func active(last, since time.Time) bool {
	return last.IsZero() || !last.Before(since)
}

// ownEvents pages back through one chat or thread until since and keeps our
// own message events. complete is false when the page budget ran out first.
func (c *Client) ownEvents(ctx context.Context, sock Socket, id string, since time.Time) (own []Event, complete bool, err error) {
	subscribe(ctx, sock, id)

	before := ""

	for range ownMaxPages {
		page, err := historyPage(ctx, sock, id, maxLimit, before)
		if err != nil {
			return own, false, err
		}

		reachedSince := false

		for _, ev := range page {
			if ev.SyncID == before {
				continue
			}

			t := EventTime(ev.InsertedAt)
			if !t.IsZero() && t.Before(since) {
				reachedSince = true
				continue
			}

			if ev.Sender == c.SelfHUID && c.SelfHUID != "" {
				own = append(own, ev)
			}
		}

		if len(page) < maxLimit || reachedSince {
			return own, true, nil
		}

		before = page[len(page)-1].SyncID
	}

	return own, false, nil
}

type wireThread struct {
	ThreadID    string `json:"thread_id"`
	ChatID      string `json:"group_chat_id"`
	Counter     int    `json:"counter"`
	LastEventAt string `json:"last_event_inserted_at"`
}

// listThreads lists the threads of one chat, or of all chats when chatID is empty.
func listThreads(ctx context.Context, sock Socket, chatID string) ([]wireThread, error) {
	var group any
	if chatID != "" {
		group = chatID
	}

	raw, err := sock.Request(ctx, "system", "thread_list",
		map[string]any{"group_chat_id": group, "limit": threadListLimit, "request_version": 2})
	if err != nil {
		return nil, fmt.Errorf("express: thread_list: %w", err)
	}

	var resp struct {
		ThreadList []wireThread `json:"thread_list"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("express: decode thread_list: %w", err)
	}

	return resp.ThreadList, nil
}
