package decide

import (
	"strings"
	"time"
)

const (
	seenOpen  = "<!-- ratchet:seen:"
	seenClose = " -->"
)

func SeenMarker(t time.Time) string {
	return seenOpen + t.UTC().Format(time.RFC3339Nano) + seenClose
}

func parseSeen(body string) (time.Time, bool) {
	k := strings.LastIndex(body, seenOpen)
	if k < 0 {
		return time.Time{}, false
	}
	rest := body[k+len(seenOpen):]
	end := strings.Index(rest, seenClose)
	if end < 0 {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, rest[:end])
	return t, err == nil
}

func (s Snapshot) seen(cs []Comment) time.Time {
	var seen time.Time
	for _, c := range cs {
		if c.Author != s.Bot {
			continue
		}
		if t, ok := parseSeen(c.Body); ok && t.After(seen) {
			seen = t
		}
	}
	return seen
}

func (s Snapshot) pending(cs []Comment, seen time.Time) (Comment, bool) {
	var p Comment
	for _, c := range cs {
		if s.trusted(c.Author) && c.Author != s.Bot && !c.At.Before(p.At) {
			p = c
		}
	}
	if p.Author == "" || !p.At.After(seen) {
		return Comment{}, false
	}
	for _, c := range cs {
		if c.Author != s.Bot || c.At.Before(p.At) {
			continue
		}
		if _, ok := parseSeen(c.Body); !ok {
			return Comment{}, false
		}
	}
	return p, true
}
