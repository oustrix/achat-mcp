package express

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// ErrInvalidSince means a since value is neither a date nor a date-time.
var ErrInvalidSince = errors.New("express: since must be YYYY-MM-DD or an ISO 8601 date-time")

// PageInfo describes one events_history page.
type PageInfo struct {
	// Full means the page reached its limit, so older events may exist.
	Full bool
	// Oldest is the time of the oldest event of the page, messages or not.
	Oldest time.Time
}

// SliceHistory orders a history page chronologically and drops messages
// older than since (zero since keeps all). hasMore reports older history that
// the caller has not reached yet.
func SliceHistory(page []Message, info PageInfo, since time.Time) (msgs []Message, hasMore bool) {
	msgs = make([]Message, 0, len(page))

	for _, m := range page {
		if since.IsZero() || !EventTime(m.InsertedAt).Before(since) {
			msgs = append(msgs, m)
		}
	}

	// The server sends newest first: reverse, then sort stably by time.
	slices.Reverse(msgs)
	slices.SortStableFunc(msgs, func(a, b Message) int {
		return EventTime(a.InsertedAt).Compare(EventTime(b.InsertedAt))
	})

	boundaryReached := !since.IsZero() && !info.Oldest.IsZero() && info.Oldest.Before(since)

	return msgs, info.Full && !boundaryReached
}

// EventTime parses a server timestamp; one without a zone is UTC. An
// unparsable value gives the zero time.
func EventTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}

	return time.Time{}
}

// ParseSince parses YYYY-MM-DD (midnight in loc) or an ISO 8601 date-time
// (in loc when it has no zone).
func ParseSince(s string, loc *time.Location) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}

	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04", time.DateOnly} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}

	return time.Time{}, fmt.Errorf("%w: %q", ErrInvalidSince, s)
}
