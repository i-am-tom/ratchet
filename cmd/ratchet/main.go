package main

import (
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	fmt.Fprintln(stderr, "usage: ratchet <command> [arguments]")
	return 2
}
