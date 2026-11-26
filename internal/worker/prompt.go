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

func Prompt(repo string, f Fetcher) func(context.Context, decide.Decision) (string, error) {
	return func(ctx context.Context, d decide.Decision) (string, error) {
		kind, ok := strings.CutPrefix(d.Action, "spawn ")
		kind, ok2 := strings.CutSuffix(kind, " worker")
		if !ok || !ok2 {
			return "", fmt.Errorf("not a spawn decision: %q", d.Action)
		}
		data := struct {
			Repo  string
			Issue *IssueContext
			PR    *PRContext
			decide.Decision
		}{Repo: repo, Decision: d}
		switch kind {
		case "issue", "discussion", "stack":
			ic, err := f.IssueContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return "", err
			}
			data.Issue = &ic
		case "PR":
			pc, err := f.PRContext(ctx, d.Number, d.LastComment)
			if err != nil {
				return "", err
			}
			data.PR = &pc
		}
		var b strings.Builder
		err := templates.ExecuteTemplate(&b, strings.ToLower(kind)+".tmpl", data)
		return b.String(), err
	}
}
