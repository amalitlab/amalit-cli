package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3996 (server#6561, cor:dmo:060:08): `memory share create` and `set-role`
// set, renew or clear a share's end time; `list` shows it and marks an ended
// share. On the wire an omitted endsAt leaves the end time as it is and null
// clears it, so the two must never be confused.

const (
	shareMem3996   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shareUser3996  = `{"data":{"user":{"id":"usr1","name":"Alice","email":"alice@acme.com","handle":"alice","githubUsername":null,"roles":[]}}}`
	shareFuture    = "2099-01-02T03:04:05Z"
	sharePast      = "2020-01-02T03:04:05Z"
	shareNoEnd     = `"endsAt":null,"ended":false`
	shareRunning   = `"endsAt":"2099-01-02T03:04:05.000Z","ended":false`
	shareIsEnded   = `"endsAt":"2020-01-02T03:04:05.000Z","ended":true`
	sharePastError = `{"errors":[{"message":"endsAt must be in the future","extensions":{"code":"BAD_USER_INPUT"}}]}`
)

func shareRow3996(end string) string {
	return `{"role":"reader",` + end + `,"grantee":` + memUserJSON + `}`
}

func shareWrite3996(field, end string) string {
	return `{"data":{"` + field + `":{"memoryShare":` + shareRow3996(end) + `}}}`
}

var shareWriters3996 = []struct{ verb, op, field string }{
	{"create", "CreateMemoryShare", "createMemoryShare"},
	{"set-role", "UpdateMemoryShareRole", "updateMemoryShareRole"},
}

func runShare3996(t *testing.T, responses map[string]string, args ...string) (map[string]json.RawMessage, string, error) {
	t.Helper()
	gql, captured := captureGraphQL(t, responses)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"memory", "share"}, args...), "--server", gql.URL))
	err := root.Execute()
	return captured, out.String(), err
}

func TestShareEndTimeWire3996(t *testing.T) {
	cases := []struct {
		name  string
		flags []string
		want  string // raw JSON of endsAt; "" means the key is absent
	}{
		{"unchanged", nil, ""},
		{"set", []string{"--ends-at", shareFuture}, `"` + shareFuture + `"`},
		{"offset is sent as written", []string{"--ends-at", "2099-01-02T03:04:05+02:00"}, `"2099-01-02T03:04:05+02:00"`},
		// The database clock decides what is past, so the CLI sends it.
		{"past is the server's to refuse", []string{"--ends-at", sharePast}, `"` + sharePast + `"`},
		{"clear", []string{"--clear-ends-at"}, `null`},
		{"clear=false changes nothing", []string{"--clear-ends-at=false"}, ""},
	}
	for _, w := range shareWriters3996 {
		for _, c := range cases {
			t.Run(w.verb+"/"+c.name, func(t *testing.T) {
				args := append([]string{w.verb, shareMem3996, "--grantee", "usr1", "--role", "reader"}, c.flags...)
				captured, _, err := runShare3996(t, map[string]string{
					"GetUser": shareUser3996, w.op: shareWrite3996(w.field, shareNoEnd),
				}, args...)
				if err != nil {
					t.Fatalf("execute: %v", err)
				}
				var vars map[string]json.RawMessage
				if err := json.Unmarshal(captured[w.op], &vars); err != nil {
					t.Fatalf("no %s call: %v", w.op, err)
				}
				got, present := vars["endsAt"]
				if present != (c.want != "") || string(got) != c.want {
					t.Errorf("endsAt: present=%v value=%s, want %q", present, got, c.want)
				}
			})
		}
	}
}

func TestShareEndTimeRefusedLocally3996(t *testing.T) {
	cases := map[string][]string{
		"set and clear": {"--ends-at", shareFuture, "--clear-ends-at"},
		"empty":         {"--ends-at", ""},
		"date only":     {"--ends-at", "2099-01-02"},
		"no zone":       {"--ends-at", "2099-01-02T03:04:05"},
		"words":         {"--ends-at", "tomorrow"},
	}
	for _, w := range shareWriters3996 {
		for name, flags := range cases {
			t.Run(w.verb+"/"+name, func(t *testing.T) {
				args := append([]string{w.verb, shareMem3996, "--grantee", "usr1", "--role", "reader"}, flags...)
				captured, _, err := runShare3996(t, map[string]string{
					"GetUser": shareUser3996, w.op: shareWrite3996(w.field, shareNoEnd),
				}, args...)
				if err == nil || exitCodeFor(err) != exitcode.Usage {
					t.Fatalf("want a usage error, got %v", err)
				}
				if !strings.Contains(err.Error(), "--ends-at") {
					t.Errorf("the refusal must name --ends-at: %v", err)
				}
				if len(captured) != 0 {
					t.Errorf("nothing may be sent, got %v", captured)
				}
			})
		}
	}
}

func TestShareEndTimeServerRefusal3996(t *testing.T) {
	for _, w := range shareWriters3996 {
		t.Run(w.verb, func(t *testing.T) {
			_, out, err := runShare3996(t, map[string]string{"GetUser": shareUser3996, w.op: sharePastError},
				w.verb, shareMem3996, "--grantee", "usr1", "--role", "reader", "--ends-at", sharePast)
			if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "endsAt must be in the future") {
				t.Fatalf("want the server's refusal at exit 2, got %v", err)
			}
			if out != "" {
				t.Errorf("no receipt may be printed, got %q", out)
			}
		})
	}
}

func TestShareEndTimeReceipt3996(t *testing.T) {
	cases := []struct {
		name, end, text string
		endsAt          any
		ended           bool
	}{
		{"never", shareNoEnd, "as reader\n", nil, false},
		{"running", shareRunning, "as reader, ends 2099-01-02T03:04:05.000Z\n", "2099-01-02T03:04:05.000Z", false},
		// A role change leaves an ended share ended: the receipt must say so.
		{"ended", shareIsEnded, "as reader, ended 2020-01-02T03:04:05.000Z (no access until the end time is renewed or cleared)\n", "2020-01-02T03:04:05.000Z", true},
	}
	for _, w := range shareWriters3996 {
		for _, c := range cases {
			t.Run(w.verb+"/"+c.name, func(t *testing.T) {
				resp := map[string]string{"GetUser": shareUser3996, w.op: shareWrite3996(w.field, c.end)}
				args := []string{w.verb, shareMem3996, "--grantee", "usr1", "--role", "reader"}
				_, text, err := runShare3996(t, resp, args...)
				if err != nil {
					t.Fatalf("execute: %v", err)
				}
				if !strings.HasSuffix(text, c.text) {
					t.Errorf("text = %q, want suffix %q", text, c.text)
				}
				_, out, err := runShare3996(t, resp, append(args, "--json")...)
				if err != nil {
					t.Fatalf("execute --json: %v", err)
				}
				var got map[string]any
				if err := json.Unmarshal([]byte(out), &got); err != nil {
					t.Fatalf("json: %v\n%s", err, out)
				}
				endsAt, has := got["endsAt"]
				if !has || endsAt != c.endsAt || got["ended"] != c.ended {
					t.Errorf("json = %v, want endsAt=%v ended=%v", got, c.endsAt, c.ended)
				}
			})
		}
	}
}

func TestShareListEndTime3996(t *testing.T) {
	resp := map[string]string{"MemoryShares": `{"data":{"memory":{"id":"` + shareMem3996 + `","canSeeShares":true,"shares":[` +
		shareRow3996(shareNoEnd) + `,` + shareRow3996(shareRunning) + `,` + shareRow3996(shareIsEnded) + `]}}}`}

	_, text, err := runShare3996(t, resp, "list", shareMem3996)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) != 4 || !strings.HasSuffix(strings.TrimSpace(lines[0]), "ENDS") {
		t.Fatalf("want a header ending in ENDS and three rows:\n%s", text)
	}
	for i, want := range []string{"—", "2099-01-02T03:04:05.000Z", "2020-01-02T03:04:05.000Z (ended)"} {
		if !strings.HasSuffix(strings.TrimSpace(lines[i+1]), want) {
			t.Errorf("row %d = %q, want suffix %q", i, lines[i+1], want)
		}
	}
	if strings.Count(text, "(ended)") != 1 {
		t.Errorf("only the ended share is marked:\n%s", text)
	}

	_, out, err := runShare3996(t, resp, "list", shareMem3996, "--json")
	if err != nil {
		t.Fatalf("execute --json: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 3 {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if v, has := rows[0]["endsAt"]; !has || v != nil || rows[0]["ended"] != false {
		t.Errorf("a share that never ends: %v", rows[0])
	}
	if rows[2]["endsAt"] != "2020-01-02T03:04:05.000Z" || rows[2]["ended"] != true {
		t.Errorf("an ended share: %v", rows[2])
	}
}

func TestShareEndTimeHelp3996(t *testing.T) {
	for _, verb := range []string{"create", "set-role"} {
		help := helpText3996(t, verb)
		for _, want := range []string{"--ends-at", "--clear-ends-at", "leaves the end time as it is", "renew"} {
			if !strings.Contains(help, want) {
				t.Errorf("share %s help must say %q:\n%s", verb, want, help)
			}
		}
	}
	for verb, want := range map[string]string{"list": "(ended)", "": "end time"} {
		if help := helpText3996(t, verb); !strings.Contains(help, want) {
			t.Errorf("share %s help must say %q:\n%s", verb, want, help)
		}
	}
}

// helpText3996 is the help of `memory share [verb]` with line wraps removed.
func helpText3996(t *testing.T, verb string) string {
	t.Helper()
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetOut(out)
	args := []string{"memory", "share"}
	if verb != "" {
		args = append(args, verb)
	}
	root.SetArgs(append(args, "--help"))
	if err := root.Execute(); err != nil {
		t.Fatalf("help: %v", err)
	}
	return strings.Join(strings.Fields(out.String()), " ")
}
