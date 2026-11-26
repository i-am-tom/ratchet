package worker

import (
	"embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/i-am-tom/ratchet/internal/decide"
)

//go:embed prompts/*.tmpl
var prompts embed.FS

var templates = template.Must(template.ParseFS(prompts, "prompts/*.tmpl"))

func Prompt(repo string) func(decide.Decision) (string, error) {
	return func(d decide.Decision) (string, error) {
		kind, ok := strings.CutPrefix(d.Action, "spawn ")
		kind, ok2 := strings.CutSuffix(kind, " worker")
		if !ok || !ok2 {
			return "", fmt.Errorf("not a spawn decision: %q", d.Action)
		}
		var b strings.Builder
		err := templates.ExecuteTemplate(&b, strings.ToLower(kind)+".tmpl", struct {
			Repo string
			decide.Decision
		}{repo, d})
		return b.String(), err
	}
}
