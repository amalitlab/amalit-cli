package team

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/modelreport"
)

// validFamilyFlag is the one check a --family value passes, for `session set-model` and `session start` alike (cli#4804): the
// two cannot disagree about what a family token looks like. Which families exist is the server's to say: the CLI checks the format only and keeps
// no list, so a well-formed token goes to the server as typed on either command (the server does not refuse an unknown one
// today: amalit-server#10032).
func validFamilyFlag(family string) error {
	if !modelreport.ValidModel(family) {
		return exitcode.Newf(exitcode.Usage, "--family must be 1–128 printable characters with no surrounding space (an empty value does not clear it)")
	}
	return nil
}

// ownModelReader is the launching tool's own report of the model it runs: the model its transcript records, proven the same way
// the model-report hook proves it (modelreport.ReadRecorded). A variable so a test can stand a tool in.
var ownModelReader = readOwnToolModel

// nativeToolFor is the model-report name of the tool a --tool value names, or "" for a tool this CLI has no report from. The
// tool's name alone classifies nothing (cor:agt:060:04: GLM runs inside claude-code); it only says whose transcript to read.
func nativeToolFor(tool string) string {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "claude", "claude-code":
		return "claude"
	case "codex":
		return "codex"
	}
	return ""
}

func readOwnToolModel(tool string) (string, bool) {
	native := nativeToolFor(tool)
	if native == "" {
		return "", false
	}
	path, ok := modelreport.OwnTranscript(native)
	if !ok {
		return "", false
	}
	var cwds []string
	if wd, err := os.Getwd(); err == nil {
		cwds = append(cwds, wd)
	}
	model, err := modelreport.ReadRecorded(path, cwds, modelreport.DefaultRoots())
	if err != nil || !modelreport.ValidModel(model) || modelreport.IsAlias(model) {
		return "", false
	}
	return model, true
}

// bindOwnModel is the model a by-hand `session start` reports when it was given none (cli#4804). The server derives the
// session's family from the model it is given (cor:agt:060:04), and a bind that reports no model and no family leaves the
// worker NO_FAMILY on the roster, which the matcher cannot place. So, for a bind that is not a host launch (a launch's own
// path records both) and was given neither --model nor --family, the model comes from the launching tool's own report for
// --tool. Nothing is guessed: not from the worker's name, the host, or the tool's name. When there is no report the start
// says so, on stderr only, and sends neither a model nor a family.
func bindOwnModel(errOut io.Writer, model, tool string, familyGiven, launched bool) string {
	if model != "" || familyGiven || launched {
		return model
	}
	if m, ok := ownModelReader(tool); ok {
		return m
	}
	_, _ = fmt.Fprintln(errOut, noteFamilyNotRecorded(tool))
	return ""
}

// noteFamilyNotRecorded says which source was missing, in fixed words: no path, no id, nothing read from the transcript.
func noteFamilyNotRecorded(tool string) string {
	why := "no --family, no --model, and no --tool to read the launching tool's own model from"
	switch {
	case strings.TrimSpace(tool) == "":
	case nativeToolFor(tool) == "":
		why = "no --family or --model was given, and this CLI has no model report for --tool " + fmt.Sprintf("%q", tool)
	default:
		why = "no --family or --model was given, and the launching tool's own model could not be read (this process is not that tool's session, or its transcript is not provable)"
	}
	return "note: family not recorded: " + why + "; the worker reads NO_FAMILY until one is reported — run `amalit team session set-model <model> --family <family>` in this worktree, or start with --family"
}
