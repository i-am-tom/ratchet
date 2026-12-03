package decide

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	proposalOpen  = "<!-- ratchet:sub-issues\n"
	proposalClose = "\n-->"
	CreatedMarker = "<!-- ratchet:sub-issues-created -->"
	// DiscussionMarker tags discussion-worker comments so unanswered can tell
	// an answer from an open question after a snapshot rebuild.
	DiscussionMarker = "<!-- ratchet:discussion -->"
	BlockedMarker    = "<!-- ratchet:blocked -->"
)

type Proposed struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func MarshalProposal(subs []Proposed) (string, error) {
	b, err := json.Marshal(subs)
	return proposalOpen + string(b) + proposalClose, err
}

func (s Snapshot) proposal(i Issue) []Proposed {
	var subs []Proposed
	var at time.Time
	for _, c := range i.Comments {
		if c.Author != s.Bot || c.At.Before(at) {
			continue
		}
		if strings.Contains(c.Body, CreatedMarker) {
			subs, at = nil, c.At
		} else if p, ok := parseProposal(c.Body); ok {
			subs, at = p, c.At
		}
	}
	return subs
}

func parseProposal(body string) ([]Proposed, bool) {
	k := strings.LastIndex(body, proposalOpen)
	if k < 0 {
		return nil, false
	}
	rest := body[k+len(proposalOpen):]
	end := strings.Index(rest, proposalClose)
	if end < 0 {
		return nil, false
	}
	var subs []Proposed
	if err := json.Unmarshal([]byte(rest[:end]), &subs); err != nil || len(subs) == 0 {
		return nil, false
	}
	return subs, true
}
