package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// hadron-cli#4100: follow-ups on memory attachments, detach --handle and the
// memory member help (cor:dmo:060:22, cor:dmo:060:07).

func TestMemoryAttachmentsJSONLimitIsThePageSize4100(t *testing.T) {
	for asked, want := range map[string]float64{"500": 200, "200": 200, "7": 7, "0": 0} {
		out, _, err := run4093(t, page4093(0, ""), "memory", "attachments", "acme.com::kb", "--limit", asked, "--json")
		if err != nil {
			t.Fatal(err)
		}
		if got := jsonDoc4093(t, out)["limit"]; got != want {
			t.Errorf("--limit %s: limit = %v, want %v", asked, got, want)
		}
	}
}

func TestMemoryAttachmentsMoreRowsKeepsLimit4100(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"default":  {nil, "More rows: --offset 2\n"},
		"user set": {[]string{"--limit", "2"}, "More rows: --offset 2 --limit 2\n"},
		"capped":   {[]string{"--limit", "500"}, "More rows: --offset 2 --limit 200\n"},
	} {
		out, _, err := run4093(t, page4093(5, rows4093()), append([]string{"memory", "attachments", "acme.com::kb"}, c.args...)...)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s: want %q in:\n%s", name, c.want, out)
		}
	}
}

func row4100(handle string) string {
	return `{"linkHandle":"h","app":{"id":"app1","urn":"hrn:app:acme.com:coach","name":"Coach"},` +
		`"attachedById":"u-attacher","attachedByHandle":` + handle + `,"createdAt":"2026-12-01T10:00:00Z","active":true}`
}

// An attacher's handle that is itself the dash placeholder is a handle, not a
// missing one; only a null or empty handle falls back to the ID.
func TestMemoryAttachmentsAttacherFallback4100(t *testing.T) {
	for handle, wantID := range map[string]bool{`null`: true, `""`: true, `"—"`: false} {
		out, _, err := run4093(t, page4093(1, row4100(handle)), "memory", "attachments", "acme.com::kb")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out, "u-attacher"); got != wantID {
			t.Errorf("handle %s: shows ID = %t, want %t:\n%s", handle, got, wantID, out)
		}
	}
}

// The follow-up command is pasted back, so the ref in it is whole.
func TestMemoryDetachFollowUpRefIsWhole4100(t *testing.T) {
	ref := "hrn:mem:acme.com:" + strings.Repeat("long-slug-", 40) + "end"
	out, _, err := run4093(t, `{"data":{"detachMemoryFromApp":true}}`, "memory", "detach", ref, "--handle", "h", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	if want := "amalit memory attachments " + ref + "\n"; !strings.Contains(out, want) {
		t.Errorf("want %q in:\n%s", want, out)
	}
}

func TestMemoryAttachmentsErrorIsNotWithheld4100(t *testing.T) {
	reply := `{"data":{"memory":{"id":"m1","appLinksPage":null}},"errors":[{"message":"boom","path":["memory","appLinksPage"],"extensions":{"code":"FORBIDDEN"}}]}`
	out, _, err := run4093(t, reply, "memory", "attachments", "acme.com::kb")
	if err == nil || exitCodeFor(err) != exitcode.Forbidden {
		t.Fatalf("want exit 8, got %v", err)
	}
	if out != "" {
		t.Errorf("nothing may be printed: %q", out)
	}
}

func TestMemoryDetachByHandleFalse4100(t *testing.T) {
	out, _, err := run4093(t, `{"data":{"detachMemoryFromApp":false}}`, "memory", "detach", "acme.com::kb", "--handle", "h", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", err)
	}
	if strings.Contains(out, "✓") {
		t.Errorf("no success claim: %q", out)
	}
}

func TestMemoryAttachmentsNullItem4100(t *testing.T) {
	out, _, err := run4093(t, page4093(1, "null"), "memory", "attachments", "acme.com::kb")
	if err == nil || exitCodeFor(err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", err)
	}
	if out != "" {
		t.Errorf("nothing may be printed: %q", out)
	}
}

const memberRule4100 = "Only an owner of the memory may do this. While an organization's group memory has no owner member, an OWNER of that organization may, acting as themselves."

func text4100(t *testing.T, args ...string) string {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(f.IOStreams.Out)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func TestMemoryMemberHelpStatesWhoMayWrite4100(t *testing.T) {
	for _, args := range [][]string{{}, {"add"}, {"set-role"}, {"rm"}} {
		h := text4100(t, append(append([]string{"memory", "member"}, args...), "--help")...)
		if !strings.Contains(h, memberRule4100) {
			t.Errorf("member %v help lacks the rule:\n%s", args, h)
		}
	}
}

func TestMemoryAttachmentsHelpAndUsage4100(t *testing.T) {
	const lists = "the memory's owner can list them with memory attachments, and so can an administrator or owner of its organization for the organization's knowledge, group and app memories."
	if h := text4100(t, "memory", "attach", "--help"); !strings.Contains(h, lists) {
		t.Errorf("attach help lacks %q:\n%s", lists, h)
	}
	const absent = "If the memory isn't attached to that App, the command still succeeds only for the memory's owner and, for an organization's knowledge, group and app memories, its administrators and owners. Anyone else is refused, so detaching your own attachment twice fails the second time. That includes whoever manages the App: managing an App gives a say only over an attachment of that memory to that App, so with no attachment its manager is refused too."
	usage := strings.ReplaceAll(strings.Join(strings.Fields(text4100(t, "agentic-usage")), " "), "`", "")
	for name, text := range map[string]string{"detach help": text4100(t, "memory", "detach", "--help"), "agentic-usage": usage} {
		if !strings.Contains(text, absent) {
			t.Errorf("%s lacks the absent-attachment sentence", name)
		}
		// cli#4503 (amalit-server#8660, cor:api:140:03): with no link the App's manager has no authority, so it is refused;
		// neither text may say the manager succeeds.
		for _, stale := range []string{"anyone who could detach any attachment", "owner, whoever manages the App and, for an organization's knowledge"} {
			if strings.Contains(text, stale) {
				t.Errorf("%s still says a missing attachment succeeds for the App's manager (%q)", name, stale)
			}
		}
	}
	const codes = "a caller with no person behind it, such as a plain App key, gets UNAUTHENTICATED (exit 3); a worker session, a run, an impersonation, or an App key acting for a person gets FORBIDDEN (exit 8)"
	if n := strings.Count(usage, codes); n != 2 {
		t.Errorf("agentic-usage states the refusal codes %d times, want 2 (attachments and detach)", n)
	}
	if !strings.Contains(usage, memberRule4100) {
		t.Errorf("agentic-usage lacks the member rule")
	}
}
