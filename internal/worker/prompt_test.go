package worker

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-tom/ratchet/internal/decide"
)

var update = flag.Bool("update", false, "rewrite golden prompts")

func TestPromptGolden(t *testing.T) {
	for name, d := range map[string]decide.Decision{
		"issue":      {Kind: "issue", Number: 7, Action: "spawn issue worker", LastComment: 1001},
		"issue-new":  {Kind: "issue", Number: 8, Action: "spawn issue worker"},
		"discussion": {Kind: "issue", Number: 9, Action: "spawn discussion worker", LastComment: 1002},
		"stack":      {Kind: "issue", Number: 50, Action: "spawn stack worker", Detail: "#51, #52", LastComment: 1003},
		"pr":         {Kind: "pr", Number: 12, Action: "spawn PR worker", Detail: "CI failed, conflicts, new comment", LastComment: 1004},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Prompt("o/r")(d)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", "prompt-"+name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestPromptRejectsNonSpawn(t *testing.T) {
	if _, err := Prompt("o/r")(decide.Decision{Action: "merge"}); err == nil {
		t.Error("want error")
	}
}
