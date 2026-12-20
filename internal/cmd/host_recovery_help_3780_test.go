package cmd

import (
	"os"
	"strings"
	"testing"
)

// #3780: a host that runs from the platform has no host file, and recovers vanished agents all the same
// (hostpoller/platform.go gives every platform worker the Orca launch; wirePlatformOrca wires the relaunch).
// The help and agentic-usage.md said "typed launch_via: orca", which read as if a file were required.
func TestHostRecoveryHelpNeedsNoHostFile3780(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "run", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	usage, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range []struct{ name, text, start, end string }{
		{"--help", out.String(), "PERIODIC RECOVERY", "After a verified relaunch"},
		{"agentic-usage.md", string(usage), "The Linux poller's periodic pass may", "Dead-tab cleanup is opt-in"},
	} {
		flat := strings.Join(strings.Fields(doc.text), " ")
		for _, gone := range []string{"typed launch_via", "typed `launch_via", "typed Orca"} {
			if strings.Contains(flat, gone) {
				t.Errorf("%s still says %q", doc.name, gone)
			}
		}
		_, rest, found := strings.Cut(flat, doc.start)
		section, _, ended := strings.Cut(rest, doc.end)
		if !found || !ended {
			t.Errorf("%s: no recovery section from %q to %q", doc.name, doc.start, doc.end)
			continue
		}
		section = strings.ReplaceAll(section, "`", "")
		for _, want := range []string{
			"with no --config",
			"needs no host file and no launch_via",
			"systemd user bus",
			"orca-daemon",
			"two consecutive",
			"The host relaunches it, not the platform",
		} {
			if !strings.Contains(section, want) {
				t.Errorf("%s: the recovery section does not say %q", doc.name, want)
			}
		}
	}
}

// One outage has two names: the sweep records ORCA_DOWN, while the poller's
// line and doctor say which proof is missing (cli#3783). Both texts say so.
func TestSweepHelpNamesBothCodesOfAnOutage3783(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "sweep", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	usage, err := os.ReadFile("agentic/agentic-usage.md")
	if err != nil {
		t.Fatal(err)
	}
	const want = "for the same outage the poller's own line names RELAUNCH_UNPROVEN_DAEMON_SCOPE (no scope) or RELAUNCH_UNPROVEN_TERMINAL_LIST"
	for name, text := range map[string]string{"--help": out.String(), "agentic-usage.md": string(usage)} {
		if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(text, "`", "")), " "), want) {
			t.Errorf("%s does not say %q", name, want)
		}
	}
}
