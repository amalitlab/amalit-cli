//go:build !windows

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/team"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"

	"context"
)

// cli#4670: a refusal reason that is a sentence or a path is `unknown` in the log and in the message, once, at the source.
func TestResetRefusalReasonThatIsNotACodeIsUnknown4670(t *testing.T) {
	handStarted4142(t)
	const text = "/home/me/secret screen text"
	reason := tp.Reason(text)
	t.Cleanup(team.SetOwnInputReaderForTest(func(context.Context, *cmdutil.Factory, string, string) (tp.InputResult, error) {
		return tp.InputResult{Contract: tp.InputContract, Input: tp.InputUnknown, Reason: &reason}, nil
	}))
	url, _ := shedServer(t, nil)
	_, _, err := clearRun(t, url, &clearStart4142{}, "--json")
	if err == nil || !strings.Contains(err.Error(), "(unknown)") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("the message says unknown and not the text: %v", err)
	}
	raw, rerr := os.ReadFile(filepath.Join(os.Getenv(team.GitDirEnv), "hadron-team-reset-log.jsonl"))
	if rerr != nil || strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), `"reason":"unknown"`) {
		t.Fatalf("the log says unknown and not the text: %v %s", rerr, raw)
	}
}
