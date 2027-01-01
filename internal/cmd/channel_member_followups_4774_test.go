package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4774: the seven follow-ups of the --channel check (#4773, the build of #4770).

type run4774Result struct {
	out, errOut string // errOut is stderr after renderFailure: what a person reads
	order       []string
	vars        map[string]json.RawMessage
	err         error
}

// run4774 runs `amalit channel ...` answering from respond, recording the operations in the order they arrived, the last
// variables of each, and the failure as the binary prints it.
func run4774(t *testing.T, respond func(op string, n int) string, args ...string) run4774Result {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	var order []string
	gql, captured := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		counts[op]++
		n := counts[op]
		order = append(order, op)
		mu.Unlock()
		return respond(op, n)
	})
	f, out := testFactory(t)
	full := append(append([]string{"channel"}, args...), "--server", gql.URL)
	root := NewRootCmd(f)
	root.SetArgs(full)
	err := root.Execute()
	if err != nil {
		renderFailure(f, full, err)
	}
	mu.Lock()
	defer mu.Unlock()
	return run4774Result{out: out.String(), errOut: f.IOStreams.ErrOut.(*strings.Builder).String(), order: append([]string{}, order...), vars: captured, err: err}
}

// Item 1: the non-terminal "needs --yes" refusal comes BEFORE the --channel read: exit 2 and zero requests. A dry run needs no
// --yes, so it still runs the check; a run with --yes checks the Channel first and writes after.
func TestChannelMemberRmWithoutYesOffATerminalIsUsageBeforeAnyRead4774(t *testing.T) {
	r := run4774(t, respond4770(membersOf4770(row4770("m9"), "", false)), "member", "rm", "m1", "--channel", "room")
	if r.err == nil || exitCodeFor(r.err) != exitcode.Usage {
		t.Fatalf("want exit 2, got %d: %v", exitCodeFor(r.err), r.err)
	}
	if len(r.order) != 0 {
		t.Errorf("zero requests expected, got %v", r.order)
	}
	if !strings.Contains(r.errOut, "--yes") {
		t.Errorf("the refusal printed must name --yes: %q", r.errOut)
	}
}

func TestChannelMemberRmWithYesReadsTheChannelBeforeTheWrite4774(t *testing.T) {
	r := run4774(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", "room", "--yes")
	if r.err != nil || strings.Join(r.order, ",") != "ChannelMembers,RemoveChannelMember" {
		t.Errorf("want the read, then the write: err=%v order=%v", r.err, r.order)
	}
	d := run4774(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", "room", "--dry-run")
	if d.err != nil || strings.Join(d.order, ",") != "ChannelMembers" {
		t.Errorf("a dry run needs no --yes and still reads, never writes: err=%v order=%v", d.err, d.order)
	}
}

// Item 2: the dry-run wording says "no write": with --channel one read is sent, so "sends no request at all" is not said
// where --channel is documented.
func TestChannelMemberDryRunWordingSaysNoWrite4774(t *testing.T) {
	for _, cmd := range []string{"rm", "update"} {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetArgs([]string{"channel", "member", cmd, "--help"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		help := strings.Join(strings.Fields(out.String()), " ")
		if !strings.Contains(help, "write nothing") {
			t.Errorf("member %s: the --dry-run flag help must say it writes nothing: %s", cmd, help)
		}
	}
	doc := agentic.Doc()
	if strings.Contains(doc, "sends no request at all, and `rm` needs no `--yes` for it") || !strings.Contains(doc, "sends no write (with `--channel`, the one read still runs)") {
		t.Error("agentic-usage.md must say a dry run sends no write, with --channel one read")
	}
}

// Item 5: an id not found while the server returned null items says rows were skipped (the count); an id found on a page
// that also has a null item is still found.
func TestChannelMemberCheckSaysWhenRowsWereSkipped4774(t *testing.T) {
	for _, w := range writes4770 {
		r := run4774(t, respond4770(membersOf4770(row4770("m9")+",null,null", "", false)), append(append([]string{}, w.args...), "--channel", "room")...)
		if r.err == nil || exitCodeFor(r.err) != exitcode.NotFound {
			t.Fatalf("%s: want exit 4, got %d: %v", w.name, exitCodeFor(r.err), r.err)
		}
		if !strings.Contains(r.err.Error(), "2 empty row") {
			t.Errorf("%s: the refusal must count the skipped rows: %v", w.name, r.err)
		}
		for _, op := range r.order {
			if op == w.op {
				t.Errorf("%s: the write was sent", w.name)
			}
		}
		found := run4774(t, respond4770(membersOf4770("null,"+row4770("m1"), "", false)), append(append([]string{}, w.args...), "--channel", "room")...)
		if found.err != nil || !strings.Contains(strings.Join(found.order, ","), w.op) {
			t.Errorf("%s: an id found beside a null item is found: err=%v order=%v", w.name, found.err, found.order)
		}
		plain := run4774(t, respond4770(membersOf4770(row4770("m9"), "", false)), append(append([]string{}, w.args...), "--channel", "room")...)
		if plain.err == nil || strings.Contains(plain.err.Error(), "skipped") || strings.Contains(plain.err.Error(), "empty row") {
			t.Errorf("%s: with nothing skipped the refusal says nothing of skipped rows: %v", w.name, plain.err)
		}
	}
}

// Item 6: the leave JSON sentence is said once, and `member update`'s Use line lists --channel.
func TestChannelMemberDocsAreConsistent4774(t *testing.T) {
	if n := strings.Count(agentic.Doc(), `{"ref":<channel>,"status":"left"}`); n != 1 {
		t.Errorf("the leave JSON sentence appears %d times in agentic-usage.md, want once", n)
	}
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"channel", "member", "update", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "update <member-id> [--active[=false]] [--can-post[=false]] [--notify all|mentions|none] [--channel <id|address>]") {
		t.Errorf("the Use line must list --channel: %s", out.String())
	}
}

// Item 7: --channel forwards the ref verbatim (no trim, no rewrite) to ChannelMembers, and the refusal prints in text mode.
func TestChannelMemberCheckForwardsTheRefVerbatim4774(t *testing.T) {
	const ref = "  hrn:node:Acme.com:team-shared:chats:Team  "
	r := run4774(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", ref, "--yes")
	if r.err != nil {
		t.Fatal(r.err)
	}
	var v struct {
		Ref string `json:"ref"`
	}
	if e := json.Unmarshal(r.vars["ChannelMembers"], &v); e != nil || v.Ref != ref {
		t.Errorf("ChannelMembers ref = %q (%v), want %q verbatim", v.Ref, e, ref)
	}
}

func TestChannelMemberCheckRefusalPrintsInTextMode4774(t *testing.T) {
	r := run4774(t, respond4770(membersOf4770(row4770("m9"), "", false)), "member", "rm", "m1", "--channel", "room", "--yes")
	if r.err == nil || exitCodeFor(r.err) != exitcode.NotFound {
		t.Fatalf("want exit 4: %v", r.err)
	}
	if !strings.Contains(r.errOut, "member m1 is not listed in that Channel") || !strings.Contains(r.errOut, "nothing was changed") {
		t.Errorf("the printed refusal: %q", r.errOut)
	}
}

// Item 7: an escape in the member id of the channelMissing error is scrubbed (SafeLine), on add's own id and on update's.
func TestChannelMissingErrorScrubsTheMemberID4774(t *testing.T) {
	esc := `\u001b[31m`
	row := strings.Replace(mine4615, `"id":"m1"`, `"id":"m1`+esc+`"`, 1)
	for _, tc := range []struct {
		key  string
		args []string
	}{
		{"addChannelMember", []string{"member", "add", "room", "--user", "holger"}},
		{"updateChannelMember", []string{"member", "update", "m1", "--active=false"}},
	} {
		if !strings.Contains(row, esc) {
			t.Fatal("the fixture did not take the escape: the test would pass vacuously")
		}
		r := run4774(t, func(string, int) string { return `{"data":{"` + tc.key + `":` + row + `,"channel":null}}}` }, tc.args...)
		if r.err == nil || strings.ContainsRune(r.err.Error(), 0x1b) || !strings.Contains(r.err.Error(), "m1") {
			t.Errorf("%s: the error must name m1 without the raw escape: %v", tc.key, r.err)
		}
	}
}
