package team

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/orca"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	tp "github.com/amalitlab/amalit-cli/v2/internal/terminalprobe"
)

// amalit-cli#4670: the reset records' reader, codes and report are hardened; nothing about how a reset behaves changes.

func logLine4670(t *testing.T, worker string, at time.Time) string {
	t.Helper()
	e := newResetLogEntry(at, worker, "", "", "", resetAgent{})
	e.Step, e.Outcome, e.FinishedAt = stepClear, "cleared", at
	return strings.TrimSuffix(string(jsonLines([]resetLogEntry{e})), "\n")
}

func TestResetLogReaderSkipsAnOverLongLineAndKeepsTheRest4670(t *testing.T) {
	now := time.Now().UTC()
	huge := strings.Repeat("x", resetLogMaxLine+5000)
	for name, tail := range map[string]string{
		"in the middle":            "\n" + logLine4670(t, "after", now) + "\n",
		"last line, no line break": "",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			body := logLine4670(t, "before", now) + "\n" + huge + tail
			if tail == "" {
				body = logLine4670(t, "before", now) + "\n" + huge
			}
			if err := os.WriteFile(filepath.Join(dir, resetLogFile), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			entries, skipped, err := readResetLog(dir)
			if err != nil || skipped != 1 {
				t.Fatalf("one skipped line, no error: skipped=%d err=%v", skipped, err)
			}
			want := 1
			if tail != "" {
				want = 2
			}
			if len(entries) != want || entries[0].Worker != "before" {
				t.Fatalf("the entries around the line are read: %+v", entries)
			}
			// The next reset is logged, and the writer drops the damaged line.
			h := cacheHandle{loc: bindingLoc{dir: dir}}
			if err := appendResetLogHeld(h, newResetLogEntry(now, "next", "", "", "", resetAgent{}), "", now); err != nil {
				t.Fatalf("an over-long line must not stop logging: %v", err)
			}
			entries, skipped, err = readResetLog(dir)
			if err != nil || skipped != 0 || entries[len(entries)-1].Worker != "next" {
				t.Fatalf("after the append: %+v skipped=%d err=%v", entries, skipped, err)
			}
		})
	}
}

func TestResetLogReaderAcceptsALineAtTheLimitAndAMissingFinalNewline4670(t *testing.T) {
	var got [][]byte
	var long []bool
	in := "a\n" + strings.Repeat("b", 10) + "\nc"
	if err := forEachLogLine(strings.NewReader(in), 10, func(l []byte, tl bool) { got = append(got, append([]byte(nil), l...)); long = append(long, tl) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || string(got[1]) != strings.Repeat("b", 10) || string(got[2]) != "c" || long[0] || long[1] || long[2] {
		t.Fatalf("a line at the limit passes: %q %v", got, long)
	}
	got, long = nil, nil
	_ = forEachLogLine(strings.NewReader(strings.Repeat("b", 11)+"\nc\n"), 10, func(l []byte, tl bool) { got = append(got, append([]byte(nil), l...)); long = append(long, tl) })
	if len(got) != 2 || !long[0] || len(got[0]) != 0 || string(got[1]) != "c" {
		t.Fatalf("a line over the limit is flagged and held as nothing: %q %v", got, long)
	}
}

func TestResetCodesAreCheckedAtTheSource4670(t *testing.T) {
	for _, r := range tp.ResetReasons {
		if got := codeOrUnknown(string(r)); got != string(r) {
			t.Errorf("a known probe reason stays as it is: %q -> %q", r, got)
		}
	}
	for _, c := range []string{refusalDraft, refusalMenu, refusalNoTerminal, refusalOrca, refusalProbe, refusalNoBinding, refusalUnsupported, "ORCA-TERMINAL.NOT_FOUND", "some_new_code"} {
		if got := codeOrUnknown(c); got != c {
			t.Errorf("a code-shaped code is kept: %q -> %q", c, got)
		}
	}
	for _, bad := range []string{"", "the screen said hello", "/home/me/secret", "a/b", strings.Repeat("a", 49), "-lead"} {
		if got := codeOrUnknown(bad); got != "unknown" {
			t.Errorf("%q is not a code: %q", bad, got)
		}
	}
	if optionalCode("") != "" || optionalCode("/etc/passwd") != "unknown" {
		t.Error("an absent code stays absent; a bad one is unknown")
	}
}

func TestResetLogCallAndEntryCarryNoFreeTextOrcaCode4670(t *testing.T) {
	c, ok := logCall(stepClear, orca.TypeResult{Reply: orcaterm.ReplyAccepted, OrcaCode: "/home/me/.ssh/id sentence"})
	if !ok || c.OrcaCode != "unknown" {
		t.Fatalf("call: %+v", c)
	}
	c, _ = logCall(stepClear, orca.TypeResult{Reply: orcaterm.ReplyAccepted, OrcaCode: "terminal_not_found"})
	if c.OrcaCode != "terminal_not_found" {
		t.Fatalf("a code stays: %+v", c)
	}
	_, entries, _ := helperLogRun(t, clearRequest{}, orca.TypeResult{Outcome: orca.TypeNotStarted, Reply: orcaterm.ReplyRefused, OrcaCode: "C:\\Users\\me a sentence"})
	for _, e := range entries {
		if strings.ContainsAny(e.OrcaCode, " \\/") {
			t.Errorf("the entry's orcaCode: %q", e.OrcaCode)
		}
	}
}

func TestResetReportShapesWhatALogSays4670(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().UTC()
	nasty := "Ev\x1b[31mil\u202eRTL" // control and bidi characters
	for _, s := range []StagedReset{
		{Worker: nasty, Outcome: "/home/me/path", Step: "/etc/passwd", AgentTool: "/usr/bin/x", AgentVersion: "1 2", At: at},
		{Worker: nasty, Outcome: "cleared", Step: "clear", AgentTool: "claude-code", AgentVersion: "2.1.358", At: at},
		{Worker: strings.Repeat("w", 600) + "A", Outcome: "cleared", Step: "clear", At: at},
		{Worker: strings.Repeat("w", 600) + "B", Outcome: "cleared", Step: "clear", At: at},
	} {
		if err := StageResetLogForTest(dir, s); err != nil {
			t.Fatal(err)
		}
	}
	tree := t.TempDir()
	if err := os.Mkdir(filepath.Join(tree, plainDirCacheName), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{resetLogFile} {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		_ = os.WriteFile(filepath.Join(tree, plainDirCacheName, name), raw, 0o600)
	}
	d := buildResetReport([]string{tree}, at.Add(-time.Hour))
	if d.Entries != 4 {
		t.Fatalf("entries: %d", d.Entries)
	}
	sum := func(m map[string]int) (n int) {
		for _, v := range m {
			n += v
		}
		return
	}
	if sum(d.ByOutcome) != 4 || sum(d.ByStep) != 4 || sum(d.ByAgent) != 4 {
		t.Fatalf("counts add up: %v %v %v", d.ByOutcome, d.ByStep, d.ByAgent)
	}
	if d.ByOutcome["unknown"] != 1 || d.ByStep["unknown"] != 1 || d.ByAgent["unknown"] != 3 || d.ByAgent["claude-code 2.1.358"] != 1 {
		t.Fatalf("a path is unknown: %v %v %v", d.ByOutcome, d.ByStep, d.ByAgent)
	}
	if len(d.Workers) != 2 {
		t.Fatalf("names equal after clipping add up: %+v", d.Workers)
	}
	for _, wk := range d.Workers {
		if len([]rune(wk.Worker)) > resetReportKeyMax {
			t.Errorf("a worker is clipped: %d runes", len([]rune(wk.Worker)))
		}
	}
	var text strings.Builder
	d.Unreadable = append(d.Unreadable, resetReportUnreadableDTO{Worker: nasty, Code: resetReportUnreadable})
	if err := writeResetReport(&text, d); err != nil {
		t.Fatal(err)
	}
	for _, r := range text.String() {
		if r != '\n' && (r < ' ' || r == 0x7f || r == '\u202e') {
			t.Fatalf("the text report holds a control or bidi character %U:\n%q", r, text.String())
		}
	}
	for _, p := range []string{"/home/me", "/etc/passwd", "/usr/bin"} {
		if strings.Contains(text.String(), p) {
			t.Errorf("a path reached the text report: %s", p)
		}
	}
}
