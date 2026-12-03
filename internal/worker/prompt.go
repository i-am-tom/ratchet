package worker

import (
	"context"
	"embed"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
)

//go:embed prompts/*.tmpl
var prompts embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{"join": strings.Join, "refs": decide.Refs}).ParseFS(prompts, "prompts/*.tmpl"))

type Prompted struct {
	Numbers     []int
	ClosedBy    []int
	Spec        Spec
	Title       string
	Adopt       []string
	Layers      []Layer
	NeedsReview bool
	Seen        time.Time
	Render      func(conflicts []string) (string, error)
	Rebase      func(branch string, conflicts []string) (string, error)
}

type Layer struct {
	Number int
	Title  string
	Branch string
	Render func() (string, error)
}

func Prompt(repo string, f Fetcher) func(context.Context, decide.Decision) (Prompted, error) {
	return func(ctx context.Context, d decide.Decision) (Prompted, error) {
		kind := d.Action.Worker()
		if kind == "" {
			return Prompted{}, fmt.Errorf("not a spawn decision: %q", d.Action)
		}
		data := struct {
			Repo      string
			Issue     *IssueContext
			PR        *PRContext
			Conflicts []string
			Branch    string
			Layer     *Layer
			decide.Decision
		}{Repo: repo, Decision: d}
		p := Prompted{Numbers: []int{d.Number}}
		switch d.Action {
		case decide.SpawnIssue, decide.SpawnDiscussion, decide.SpawnStack:
			ic, err := f.IssueContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.Issue = &ic
			p.Title = ic.Title
			p.Seen = ic.lastComment()
			for _, sub := range ic.SubIssues {
				p.Numbers = append(p.Numbers, sub.Number)
			}
			if d.Action == decide.SpawnIssue {
				p.Spec = Spec{Branch: fmt.Sprintf("claude/issue-%d-%s", d.Number, slug(ic.Title))}
			}
			if d.Action == decide.SpawnStack {
				p.Adopt = d.Adopt
				for _, n := range d.Layers {
					l := Layer{Number: n}
					for _, sub := range ic.SubIssues {
						if sub.Number == n {
							l.Title = sub.Title
						}
					}
					l.Branch = fmt.Sprintf("claude/issue-%d-%s", n, slug(l.Title))
					layer := l
					l.Render = func() (string, error) {
						data.Layer = &layer
						var b strings.Builder
						err := templates.ExecuteTemplate(&b, "stack.tmpl", data)
						return b.String(), err
					}
					p.Layers = append(p.Layers, l)
				}
			}
		case decide.SpawnPR:
			pc, err := f.PRContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.PR = &pc
			p.Title = pc.Title
			p.Seen = pc.lastComment()
			for _, i := range pc.Closes {
				p.Numbers = append(p.Numbers, i.Number)
			}
			p.ClosedBy = decide.ParseClosedBy(pc.Body)
			p.Spec = Spec{Head: pc.Head, Base: pc.Base, Stack: d.Adopt}
			p.Rebase = func(branch string, conflicts []string) (string, error) {
				data.Branch, data.Conflicts = branch, conflicts
				var b strings.Builder
				err := templates.ExecuteTemplate(&b, "rebase.tmpl", data)
				return b.String(), err
			}
		case decide.SpawnReview:
			pc, err := f.PRContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.PR = &pc
			p.Title = pc.Title
			p.Seen = pc.lastComment()
			p.Spec = Spec{Detach: pc.Head}
			p.NeedsReview = true
		}
		p.Render = func(conflicts []string) (string, error) {
			data.Conflicts = conflicts
			var b strings.Builder
			err := templates.ExecuteTemplate(&b, kind+".tmpl", data)
			return b.String(), err
		}
		return p, nil
	}
}

func slug(title string) string {
	var b []rune
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b = append(b, r)
		case len(b) > 0 && b[len(b)-1] != '-':
			b = append(b, '-')
		}
	}
	s := strings.Trim(string(b), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		return "issue"
	}
	return s
}
