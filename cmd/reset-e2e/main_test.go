package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestARunRefusesANonDisposableWorkerBeforeAnythingElse(t *testing.T) {
	var out, errOut bytes.Buffer
	code := run([]string{"run", "--driver", "/bin/true", "--worker", "Jonas", "--test-app", "a", "--scratch-root", "/tmp/r", "--worktree", "/tmp/r/w"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "not-disposable") {
		t.Fatalf("code %d: %s", code, errOut.String())
	}
}

func TestACaseOrShapeThatDoesNotExistIsRefused(t *testing.T) {
	base := []string{"run", "--driver", "/bin/true", "--worker", "e2e-disposable-a", "--test-app", "a", "--scratch-root", "/tmp/r", "--worktree", "/tmp/r/w"}
	for _, extra := range [][]string{{"--cases", "nope"}, {"--shapes", "nope"}} {
		var out, errOut bytes.Buffer
		if code := run(append(append([]string{}, base...), extra...), &out, &errOut); code != 2 {
			t.Fatalf("%v: code %d", extra, code)
		}
	}
}

func TestTheCaseTableIsListed(t *testing.T) {
	var out, errOut bytes.Buffer
	if run([]string{"cases"}, &out, &errOut) != 0 || !strings.Contains(out.String(), "reply-dropped") {
		t.Fatalf("%s", out.String())
	}
}
