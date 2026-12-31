// Command schemadrift decides whether a regenerated genqlient client differs from the
// committed one in a way that can break the CLI (hadron-cli#4737).
package main

import (
	"fmt"
	"os"
)

// Result is what Compare found.
type Result struct {
	Fires      []string // changes that can break an operation the CLI uses
	Ignored    []string // changes that cannot: doc comments, an optional input field the CLI does not send
	Operations []string // the operations compared
}

// Compare is the old check: any byte difference fires.
func Compare(oldSrc, newSrc []byte) (Result, error) {
	var r Result
	if string(oldSrc) != string(newSrc) {
		r.Fires = append(r.Fires, "generated client differs")
	}
	return r, nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: schemadrift <committed generated.go> <regenerated generated.go>")
		os.Exit(2)
	}
	a, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	r, err := Compare(a, b)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if len(r.Fires) > 0 {
		os.Exit(1)
	}
}
