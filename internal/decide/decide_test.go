package decide

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var update = flag.Bool("update", false, "rewrite golden files")

type golden struct {
	Snapshot `yaml:",inline"`
	Running  Running `yaml:"running"`
}

func load(t *testing.T, dir string) golden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "snapshot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var c golden
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGolden(t *testing.T) {
	snaps, err := filepath.Glob("testdata/*/snapshot.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, snap := range snaps {
		dir := filepath.Dir(snap)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			c := load(t, dir)
			var b strings.Builder
			for _, d := range Decide(c.Snapshot, c.Running) {
				b.WriteString(d.String() + "\n")
			}
			got := b.String()
			path := filepath.Join(dir, "want.txt")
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
