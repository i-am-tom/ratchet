package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestNoSubcommand(t *testing.T) {
	var stderr bytes.Buffer
	if code := run(nil, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.HasPrefix(stderr.String(), "usage: ratchet") {
		t.Errorf("stderr = %q, want usage", stderr.String())
	}
}
