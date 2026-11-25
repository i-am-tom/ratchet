package main

import (
	"fmt"
	"io"
	"os"
)

const usage = "usage: ratchet <command> [arguments]\n"

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

// No subcommands exist yet, so every invocation is a usage error.
func run(args []string, stderr io.Writer) int {
	fmt.Fprint(stderr, usage)
	return 2
}
