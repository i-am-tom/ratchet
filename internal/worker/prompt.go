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

var templates = template.Must(template.ParseFS(prompts, "prompts/*.tmpl"))

type Prompted struct {
	Text    string
	Numbers []int
}

func Prompt(repo string, f Fetcher) func(context.Context, decide.Decision) (Prompted, error) {
	return func(ctx context.Context, d decide.Decision) (Prompted, error) {
		kind, ok := strings.CutPrefix(d.Action, "spawn ")
		kind, ok2 := strings.CutSuffix(kind, " worker")
		if !ok || !ok2 {
			return Prompted{}, fmt.Errorf("not a spawn decision: %q", d.Action)
		}
		data := struct {
			Repo  string
			Issue *IssueContext
			PR    *PRContext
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
			for _, sub := range ic.SubIssues {
				p.Numbers = append(p.Numbers, sub.Number)
			}
		case "PR":
			pc, err := f.PRContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return Prompted{}, err
			}
			data.PR = &pc
			for _, i := range pc.Closes {
				p.Numbers = append(p.Numbers, i.Number)
			}
		}
		var b strings.Builder
		err := templates.ExecuteTemplate(&b, strings.ToLower(kind)+".tmpl", data)
		p.Text = b.String()
		return p, err
	}
}
