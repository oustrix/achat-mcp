// Package express reads chats, history and threads of the eXpress messenger
// and turns encrypted events into plain messages.
package express

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/oustrix/achat-mcp/internal/crypto"
)

// AllMentionHUID is the reserved huid of an "@all" mention.
const AllMentionHUID = "8551ce6a-a2aa-5aad-b0e4-0301e65e73e8"

var (
	// ErrKeyNotForUs means the message key is sealed for another key_id.
	ErrKeyNotForUs = errors.New("express: message key is not for our key_id")
	// ErrNoKey means the event carries no message key.
	ErrNoKey = errors.New("express: event has no message key")
)

// mentionToken matches "@{mention:<id>}" in a message body.
var mentionToken = regexp.MustCompile(`@\{mention:([0-9a-zA-Z-]+)\}`)

// EventKey is the message key sealed for one key_id.
type EventKey struct {
	Algo  string `json:"algo"`
	Key   string `json:"key"`
	KeyID string `json:"key_id"`
}

// EventMeta is the event metadata the server adds.
type EventMeta struct {
	ThreadStarted bool `json:"thread_started"`
	Activities    struct {
		ReactionCounters string `json:"reaction_counters"`
	} `json:"activities"`
}

// Event is one history event as the server sends it.
type Event struct {
	SyncID      string `json:"sync_id"`
	EventType   string `json:"event_type"`
	GroupChatID string `json:"group_chat_id"`
	Sender      string `json:"sender"`
	SenderKeyID string `json:"sender_key_id"`
	InsertedAt  string `json:"inserted_at"`
	// Payload is the sealed body (base64) when the server sends a string.
	Payload string `json:"payload"`
	// PlainPayload is the payload when the server sends an object instead:
	// service events, and messages that are not encrypted.
	PlainPayload json.RawMessage `json:"-"`
	Key          *EventKey       `json:"key"`
	Meta         EventMeta       `json:"meta"`
	EditedAt     *string         `json:"edited_at"`
}

// UnmarshalJSON accepts a payload that is a string or an object.
func (e *Event) UnmarshalJSON(data []byte) error {
	type plain Event

	var wire struct {
		*plain
		Payload json.RawMessage `json:"payload"`
	}

	wire.plain = (*plain)(e)

	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	e.Payload, e.PlainPayload = "", nil

	switch raw := wire.Payload; {
	case len(raw) == 0 || string(raw) == "null":
	case raw[0] == '"':
		return json.Unmarshal(raw, &e.Payload)
	default:
		e.PlainPayload = raw
	}

	return nil
}

// Keys are our cts key, used to open message keys.
type Keys struct {
	CTSKeyID   string
	CTSPrivate *[crypto.KeySize]byte
}

// Reply is the message a message answers.
type Reply struct {
	SyncID string
	Sender string
	Body   string
}

// Attachment describes a file attached to a message.
type Attachment struct {
	FileName string
	MimeType string
	Size     int64
}

// Message is a decrypted message. Mention tokens in Body name huids.
type Message struct {
	SyncID        string
	ChatID        string
	Sender        string
	InsertedAt    string
	Type          string
	Body          string
	Mentions      []string
	Reply         *Reply
	Attachment    *Attachment
	ThreadStarted bool
	Reactions     string
	EditedAt      string
}

type wirePayload struct {
	Type     string        `json:"type"`
	Body     string        `json:"body"`
	Mentions []wireMention `json:"mentions"`
	Reply    *struct {
		SyncID  string `json:"sync_id"`
		Payload struct {
			From string `json:"from"`
			Body string `json:"body"`
		} `json:"payload"`
	} `json:"reply"`
	Payload *struct {
		FileName     string `json:"file_name"`
		FileMimeType string `json:"file_mime_type"`
		FileSize     int64  `json:"file_size"`
	} `json:"payload"`
}

type wireMention struct {
	MentionType string `json:"mention_type"`
	MentionID   string `json:"mention_id"`
	MentionData struct {
		UserHUID string `json:"user_huid"`
	} `json:"mention_data"`
}

// DecryptEvent opens a message event: the message key with nacl.box from the
// sender's public key, then the body with the "<chat>:<sync_id>" AAD.
func DecryptEvent(ev Event, keys Keys, senderPub []byte) (Message, error) {
	if ev.Key == nil {
		return Message{}, ErrNoKey
	}

	if ev.Key.KeyID != keys.CTSKeyID {
		return Message{}, fmt.Errorf("%w: %s", ErrKeyNotForUs, ev.Key.KeyID)
	}

	if len(senderPub) != crypto.KeySize {
		return Message{}, fmt.Errorf("%w: sender public key is %d bytes", crypto.ErrMalformed, len(senderPub))
	}

	sealedKey, err := base64.StdEncoding.DecodeString(ev.Key.Key)
	if err != nil {
		return Message{}, fmt.Errorf("%w: message key: %w", crypto.ErrMalformed, err)
	}

	msgKey, err := crypto.OpenBox(sealedKey, (*[crypto.KeySize]byte)(senderPub), keys.CTSPrivate)
	if err != nil {
		return Message{}, fmt.Errorf("express: message key: %w", err)
	}

	sealedBody, err := base64.StdEncoding.DecodeString(ev.Payload)
	if err != nil {
		return Message{}, fmt.Errorf("%w: payload: %w", crypto.ErrMalformed, err)
	}

	plain, err := crypto.OpenPayload(sealedBody, msgKey, ev.GroupChatID, ev.SyncID)
	if err != nil {
		return Message{}, fmt.Errorf("express: payload: %w", err)
	}

	var p wirePayload
	if err := json.Unmarshal(plain, &p); err != nil {
		return Message{}, fmt.Errorf("express: decode payload: %w", err)
	}

	return toMessage(ev, p), nil
}

// PlainMessage reads a message whose payload came unencrypted.
func PlainMessage(ev Event) (Message, error) {
	var p wirePayload
	if err := json.Unmarshal(ev.PlainPayload, &p); err != nil {
		return Message{}, fmt.Errorf("express: decode plain payload: %w", err)
	}

	return toMessage(ev, p), nil
}

func toMessage(ev Event, p wirePayload) Message {
	body := mentionsToHUIDs(p.Body, p.Mentions)

	msg := Message{
		SyncID:        ev.SyncID,
		ChatID:        ev.GroupChatID,
		Sender:        ev.Sender,
		InsertedAt:    ev.InsertedAt,
		Type:          p.Type,
		Body:          body,
		Mentions:      mentionedHUIDs(body),
		ThreadStarted: ev.Meta.ThreadStarted,
		Reactions:     ev.Meta.Activities.ReactionCounters,
	}

	if ev.EditedAt != nil {
		msg.EditedAt = *ev.EditedAt
	}

	if p.Reply != nil && p.Reply.SyncID != "" {
		msg.Reply = &Reply{SyncID: p.Reply.SyncID, Sender: p.Reply.Payload.From, Body: p.Reply.Payload.Body}
	}

	if p.Payload != nil && p.Payload.FileName != "" {
		msg.Attachment = &Attachment{
			FileName: p.Payload.FileName,
			MimeType: p.Payload.FileMimeType,
			Size:     p.Payload.FileSize,
		}
	}

	return msg
}

// mentionsToHUIDs rewrites body tokens from per-message mention ids to huids.
func mentionsToHUIDs(body string, mentions []wireMention) string {
	if len(mentions) == 0 {
		return body
	}

	huids := make(map[string]string, len(mentions))

	for _, m := range mentions {
		if m.MentionType == "all" {
			huids[m.MentionID] = AllMentionHUID
		} else if m.MentionData.UserHUID != "" {
			huids[m.MentionID] = m.MentionData.UserHUID
		}
	}

	return mentionToken.ReplaceAllStringFunc(body, func(token string) string {
		id := mentionToken.FindStringSubmatch(token)[1]
		if huid, ok := huids[id]; ok {
			return "@{mention:" + huid + "}"
		}

		return token
	})
}

func mentionedHUIDs(body string) []string {
	var out []string
	for _, m := range mentionToken.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}

	return out
}
