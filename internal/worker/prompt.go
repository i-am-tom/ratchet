package worker

import (
	"context"
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/i-am-tom/ratchet/internal/decide"
)

//go:embed prompts/*.tmpl
var prompts embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{"join": strings.Join}).ParseFS(prompts, "prompts/*.tmpl"))

type Prompted struct {
	Numbers []int
	Spec    Spec
	Title   string
	Render  func(conflicts []string) (string, error)
}

func Prompt(repo string, f Fetcher) func(context.Context, decide.Decision) (Prompted, error) {
	return func(ctx context.Context, d decide.Decision) (Prompted, error) {
		kind, ok := strings.CutPrefix(d.Action, "spawn ")
		kind, ok2 := strings.CutSuffix(kind, " worker")
		if !ok || !ok2 {
			return Prompted{}, fmt.Errorf("not a spawn decision: %q", d.Action)
		}
		data := struct {
			Repo      string
			Issue     *IssueContext
			PR        *PRContext
			Conflicts []string
			decide.Decision
		}{Repo: repo, Decision: d}
		p := Prompted{Numbers: []int{d.Number}}
		switch kind {
		case "issue", "discussion", "stack":
			ic, err := f.IssueContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.Issue = &ic
			p.Title = ic.Title
			for _, sub := range ic.SubIssues {
				p.Numbers = append(p.Numbers, sub.Number)
			}
			if kind == "issue" {
				p.Spec = Spec{Branch: fmt.Sprintf("claude/issue-%d-%s", d.Number, slug(ic.Title))}
			}
		case "PR":
			pc, err := f.PRContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.PR = &pc
			p.Title = pc.Title
			for _, i := range pc.Closes {
				p.Numbers = append(p.Numbers, i.Number)
			}
			p.Spec = Spec{Head: pc.Head, Base: pc.Base}
		}
		p.Render = func(conflicts []string) (string, error) {
			data.Conflicts = conflicts
			var b strings.Builder
			err := templates.ExecuteTemplate(&b, strings.ToLower(kind)+".tmpl", data)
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
