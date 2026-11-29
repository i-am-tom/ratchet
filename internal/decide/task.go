package decide

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Task is an issue Ratchet opens on a schedule. The current period is
// stamped into the title, so the issue on GitHub is the durable record that
// the period is covered: however often Ratchet restarts, it opens at most
// one issue per task per period.
type Task struct {
	Title string `yaml:"title"`
	Body  string `yaml:"body"`
	Every string `yaml:"every"` // day, week or month
}

// Stamp returns the issue title for the period containing now.
func (t Task) Stamp(now time.Time) string {
	now = now.UTC()
	var period string
	switch t.Every {
	case "day":
		period = now.Format("2006-01-02")
	case "week":
		y, w := now.ISOWeek()
		period = fmt.Sprintf("%d-W%02d", y, w)
	default:
		period = now.Format("2006-01")
	}
	return fmt.Sprintf("%s (%s)", t.Title, period)
}

func (s Snapshot) tasks() []Decision {
	var ds []Decision
	for _, t := range s.Tasks {
		title := t.Stamp(s.Now)
		if s.hasIssue(title) || slices.Contains(s.TaskTitles, title) {
			continue
		}
		ds = append(ds, Decision{Kind: "task", Ref: title, Action: OpenIssue, Body: t.Body})
	}
	return ds
}

func (s Snapshot) hasIssue(title string) bool {
	for _, i := range s.Issues {
		if i.Title == title {
			return true
		}
	}
	return false
}

// isTask reports whether i was opened for a configured task. The owner
// authorised the task by writing it into the config, so unlike other
// bot-authored issues it doesn't await sign-off.
func (s Snapshot) isTask(i Issue) bool {
	for _, t := range s.Tasks {
		if strings.HasPrefix(i.Title, t.Title+" (") && strings.HasSuffix(i.Title, ")") {
			return true
		}
	}
	return false
}
