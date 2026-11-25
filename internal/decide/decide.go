package decide

import (
	"fmt"
	"time"
)

type Snapshot struct {
	Bot     string   `yaml:"bot"`
	Owner   string   `yaml:"owner"`
	Trusted []string `yaml:"trusted"`
	Issues  []Issue  `yaml:"issues"`
	PRs     []PR     `yaml:"prs"`
}

type Issue struct {
	Number    int        `yaml:"number"`
	Author    string     `yaml:"author"`
	Body      string     `yaml:"body"`
	Comments  []Comment  `yaml:"comments"`
	SubIssues []SubIssue `yaml:"sub_issues"`
	PRs       []int      `yaml:"prs"`
	BlockedBy []int      `yaml:"blocked_by"`
}

type SubIssue struct {
	Number int    `yaml:"number"`
	State  string `yaml:"state"`
}

type PR struct {
	Number    int       `yaml:"number"`
	Author    string    `yaml:"author"`
	Draft     bool      `yaml:"draft"`
	Base      string    `yaml:"base"`
	Head      string    `yaml:"head"`
	SHA       string    `yaml:"sha"`
	CI        string    `yaml:"ci"`
	Mergeable string    `yaml:"mergeable"`
	Reviews   []Review  `yaml:"reviews"`
	Comments  []Comment `yaml:"comments"`
	Threads   []Thread  `yaml:"threads"`
}

type Comment struct {
	ID     int64     `yaml:"id"`
	Author string    `yaml:"author"`
	Body   string    `yaml:"body"`
	At     time.Time `yaml:"at"`
}

type Review struct {
	Author string    `yaml:"author"`
	State  string    `yaml:"state"`
	At     time.Time `yaml:"at"`
}

type Thread struct {
	Resolved bool      `yaml:"resolved"`
	Comments []Comment `yaml:"comments"`
}

type Running struct {
	Issues []int `yaml:"issues"`
	PRs    []int `yaml:"prs"`
	Stacks []int `yaml:"stacks"`
}

type Decision struct {
	Kind        string
	Number      int
	Action      string
	Detail      string
	LastComment int64
}

func (d Decision) String() string {
	s := fmt.Sprintf("%s #%d: %s", d.Kind, d.Number, d.Action)
	if d.Detail != "" {
		s += ": " + d.Detail
	}
	if d.LastComment != 0 {
		s += fmt.Sprintf(" (seen %d)", d.LastComment)
	}
	return s
}

func Decide(s Snapshot, r Running) []Decision {
	var ds []Decision
	for _, i := range s.Issues {
		ds = append(ds, Decision{Kind: "issue", Number: i.Number, Action: "skip", Detail: "no rule", LastComment: last(i.Comments).ID})
	}
	for _, p := range s.PRs {
		ds = append(ds, Decision{Kind: "pr", Number: p.Number, Action: "skip", Detail: "no rule", LastComment: lastPR(p).ID})
	}
	return ds
}

func last(cs []Comment) Comment {
	var l Comment
	for _, c := range cs {
		if !c.At.Before(l.At) {
			l = c
		}
	}
	return l
}

func lastPR(p PR) Comment {
	cs := p.Comments
	for _, t := range p.Threads {
		cs = append(cs, t.Comments...)
	}
	return last(cs)
}
