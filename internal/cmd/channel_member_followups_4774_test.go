package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmd/agentic"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4774: the seven P3 follow-ups of the --channel check (#4773). Item 1 is the one behaviour change; item 5 changes a
// refusal's wording; the rest are docs, comments and pins.

// Item 1, red on main: `member rm` off a terminal without --yes is the usage refusal the help promises (exit 2, nothing
// sent), BEFORE the --channel read. On main the read ran first, so an unlisted id answered exit 4 after a request.
func TestChannelMemberRmNeedsYesBeforeTheChannelRead4774(t *testing.T) {
	for name, page := range map[string]string{
		"id not listed": membersOf4770(row4770("m9"), "", false),
		"id listed":     membersOf4770(row4770("m1"), "", false),
	} {
		r := run4755(t, respond4770(page), "member", "rm", "m1", "--channel", "room")
		if r.err == nil || exitCodeFor(r.err) != exitcode.Usage || !strings.Contains(r.err.Error(), "--yes") {
			t.Errorf("%s: want exit 2 naming --yes, got %d: %v", name, exitCodeFor(r.err), r.err)
		}
		if len(r.requests) != 0 {
			t.Errorf("%s: nothing may be sent before the usage refusal: %v", name, r.requests)
		}
	}
	// --yes still checks the Channel first, then writes (unchanged).
	r := run4755(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", "room", "--yes")
	if r.err != nil || r.requests["ChannelMembers"] != 1 || r.requests["RemoveChannelMember"] != 1 {
		t.Errorf("--yes: err=%v requests=%v", r.err, r.requests)
	}
	// --dry-run needs no --yes and still runs the read (a read is not a write).
	d := run4755(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", "room", "--dry-run")
	if d.err != nil || d.requests["ChannelMembers"] != 1 || d.requests["RemoveChannelMember"] != 0 {
		t.Errorf("--dry-run: err=%v requests=%v", d.err, d.requests)
	}
}

// Item 2, red on main: a dry run with --channel sends one read and no write, and the help says "no write", not "nothing".
func TestChannelMemberDryRunWordingSaysNoWrite4774(t *testing.T) {
	for _, cmd := range []string{"rm", "update"} {
		h := channelHelp4762(t, "member", cmd)
		if !strings.Contains(h, "send no write") {
			t.Errorf("member %s --dry-run flag must say it sends no write:\n%s", cmd, h)
		}
	}
	doc := agentic.Doc()
	i := strings.Index(doc, "# **OTHER PEOPLE'S ROWS")
	if i < 0 {
		t.Fatal("the member rows paragraph moved")
	}
	para := doc[i:]
	if j := strings.Index(para, "\n"); j > 0 {
		para = para[:j]
	}
	if strings.Contains(para, "sends no request at all") || !strings.Contains(para, "sends no write") {
		t.Errorf("the member rows paragraph must say a dry run sends no write (with --channel, one read):\n%s", para)
	}
}

// Item 5, red on main: a null element in the page is counted in the refusal, the refusal stays exit 4 with nothing written,
// and an id that IS on a page that also has a null item is still found.
func TestChannelMemberWritesCheckSaysRowsWereSkipped4774(t *testing.T) {
	for _, w := range writes4770 {
		args := append(append([]string{}, w.args...), "--channel", "room")
		r := run4755(t, respond4770(membersOf4770(row4770("m9")+",null,null", "", false)), args...)
		if r.err == nil || exitCodeFor(r.err) != exitcode.NotFound || r.requests[w.op] != 0 {
			t.Fatalf("%s: want exit 4 and no write: err=%v requests=%v", w.name, r.err, r.requests)
		}
		if !strings.Contains(r.err.Error(), "2 row(s)") || !strings.Contains(r.err.Error(), "skipped") {
			t.Errorf("%s: the refusal must say 2 rows were skipped: %v", w.name, r.err)
		}
		clean := run4755(t, respond4770(membersOf4770(row4770("m9"), "", false)), args...)
		if strings.Contains(clean.err.Error(), "skipped") {
			t.Errorf("%s: nothing was skipped, so nothing is said: %v", w.name, clean.err)
		}
		found := run4755(t, respond4770(membersOf4770("null,"+row4770("m1"), "", false)), args...)
		if found.err != nil || found.requests[w.op] != 1 {
			t.Errorf("%s: an id found beside a null item goes on: err=%v requests=%v", w.name, found.err, found.requests)
		}
	}
}

// Item 6, red on main: the leave JSON sentence is said once in agentic-usage, and `member update`'s Use line lists --channel.
func TestChannelMemberDocsHaveNoDuplicateAndUseListsChannel4774(t *testing.T) {
	if n := strings.Count(agentic.Doc(), `"status":"left"`); n != 1 {
		t.Errorf("the leave JSON sentence appears %d times in the contract, want once", n)
	}
	if h := channelHelp4762(t, "member", "update"); !strings.Contains(h, "[--channel <id|address>]") {
		t.Errorf("member update's usage line must list --channel:\n%s", h)
	}
}

// Item 7: --channel forwards the ref exactly as typed, and the refusal is the same in text mode. Pins only.
func TestChannelFlagIsForwardedVerbatim4774(t *testing.T) {
	const ref = "hrn:node:acme.com:team-shared:chats:team"
	_, captured, err := run4615(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "update", "m1", "--active=false", "--channel", " "+ref+" ")
	if err != nil {
		t.Fatal(err)
	}
	if v := decodeVars2990(t, captured["ChannelMembers"]); v["ref"] != " "+ref+" " {
		t.Errorf("ChannelMembers ref = %q, want the flag exactly as typed", v["ref"])
	}
}

// Item 7: an escape sequence in the member id is not printed raw by the write-without-its-Channel error. Red against a
// mutant that drops SafeLine in channelMissing.
func TestChannelMissingErrorScrubsTheMemberID4774(t *testing.T) {
	esc := `\u001b[31m`
	row := strings.Replace(mine4615, `"id":"m1"`, `"id":"m1`+esc+`"`, 1)
	r := run4755(t, func(op string, _ int) string {
		return `{"data":{"updateChannelMember":` + row + `,"channel":null}}}`
	}, "member", "update", "m1", "--active=false")
	if r.err == nil || exitCodeFor(r.err) != exitcode.Error {
		t.Fatalf("want exit 1: %v", r.err)
	}
	if strings.ContainsRune(r.err.Error(), 0x1b) {
		t.Errorf("a raw escape reached the terminal in the error: %q", r.err.Error())
	}
	if !strings.Contains(r.err.Error(), "m1") {
		t.Errorf("the error still names the member: %v", r.err)
	}
}

// cli#4778: `member rm` refuses off a terminal with the very text and code `cmdutil.Confirm` gives, from the one shared rule.
func TestChannelMemberRmRefusalIsConfirmsRefusal4778(t *testing.T) {
	off, _, _ := output.Test()
	want := cmdutil.Confirm(off, false, "Proceed?")
	r := run4755(t, respond4770(membersOf4770(row4770("m1"), "", false)), "member", "rm", "m1", "--channel", "room")
	if r.err == nil || want == nil || r.err.Error() != want.Error() || exitCodeFor(r.err) != exitcode.Usage {
		t.Errorf("member rm: want %v (exit 2), got %d: %v", want, exitCodeFor(r.err), r.err)
	}
}
