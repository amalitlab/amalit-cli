package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// An empty --sort value is not an absent flag (cli#4191): it exits 2 with nothing sent, alone or beside a real key.
func emptySortArgs4191(field string) [][]string {
	return [][]string{
		{"--sort", ""},
		{"--sort="},
		{"--sort", "", "--sort", field},
	}
}

func TestTaskListEmptySortRefused4191(t *testing.T) {
	for _, args := range emptySortArgs4191("status") {
		calls, _, err := runTeamTask(t, taskResponses(), append([]string{"team", "task", "list"}, args...)...)
		if exitCodeFor(err) != exitcode.Usage {
			t.Errorf("%q: want exit 2, got %v", args, err)
		}
		for _, c := range *calls {
			if strings.HasPrefix(c.Op, "AgentTaskList") {
				t.Errorf("%q: nothing may be sent, saw %s", args, c.Op)
			}
		}
	}
}

func TestAssetListEmptySortRefused4191(t *testing.T) {
	for _, args := range emptySortArgs4191("filename") {
		argv := append([]string{"asset", "list", "--all"}, args...)
		captured, _, err := run1341(t, map[string]string{"GetMemory": assetMemoryResp}, argv...)
		refused1341(t, captured, err, strings.Join(argv, " "), "ListAssetsSorted", "MemoryAssetsSorted", "ListAssets", "MemoryAssets")
	}
}

func TestSessionListEmptySortRefused4191(t *testing.T) {
	for _, args := range emptySortArgs4191("type") {
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return sessions4126Empty }, append([]string{"team", "session", "list"}, args...)...)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("%q: code %d, calls %v, stderr %s", args, code, ops, stderr)
		}
	}
}

func TestUsageEventsEmptySortRefused4191(t *testing.T) {
	for _, args := range emptySortArgs4191("type") {
		_, stderr, code, _, ops := sort4126Run(t, func(string) string { return usage4126Empty }, append([]string{"usage", "events"}, args...)...)
		if code != exitcode.Usage || len(ops) != 0 {
			t.Errorf("%q: code %d, calls %v, stderr %s", args, code, ops, stderr)
		}
	}
}
