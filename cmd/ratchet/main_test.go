package main

import (
	"strings"
	"testing"
)

func TestNoSubcommandPrintsUsage(t *testing.T) {
	var stderr strings.Builder
	if code := run(nil, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if got := stderr.String(); got != usage {
		t.Errorf("stderr = %q, want %q", got, usage)
	}
}
