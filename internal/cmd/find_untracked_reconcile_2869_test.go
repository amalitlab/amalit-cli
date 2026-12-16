package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/intake"
)

// Ownership comes ONLY from the adapter answer, never from tracker-shaped ids.
// A second change distinguishes skipping one item from stopping or skipping all.
func TestReconcileForeignAnswerAdvancesButOwnedRefusalHolds2869(t *testing.T) {
	for _, kind := range []string{"REASSIGNED", "RELEASED", "CANCELLED"} {
		for _, refuseOwned := range []bool{false, true} {
			for _, asJSON := range []bool{false, true} {
				t.Run(kind+"/refuse="+map[bool]string{true: "yes", false: "no"}[refuseOwned]+"/json="+map[bool]string{true: "yes", false: "no"}[asJSON], func(t *testing.T) {
					path, log := fakeAdapter1962(t, describeAll1962, "")
					body := `case "$req" in *'"externalId":"opaque:not-mine"'*) echo '{"notMine":true}';; *) echo '{}';; esac`
					if refuseOwned {
						body = strings.Replace(body, "*) echo '{}'", "*) echo 'owned refusal' >&2; exit 2", 1)
					}
					script, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					s := string(script)
					for _, call := range []string{"mark-tracked", "untrack", "report"} {
						s = strings.Replace(s, call+") echo '{}'", call+") "+body, 1)
					}
					if err := os.WriteFile(path, []byte(s), 0o755); err != nil {
						t.Fatal(err)
					}
					args := []string{}
					if asJSON {
						args = append(args, "--json")
					}
					_, out, stderr, err := run1962(t, path, feed1962(false, "c2",
						change1962(kind, "opaque:not-mine", "c1", "t1", "AT1.1", "wkr9", "Gus"),
						change1962(kind, "opaque:ours", "c2", "t2", "AT1.2", "wkr9", "Gus")), args...)
					if refuseOwned {
						if exitCodeFor(err) != exitcode.Error {
							t.Fatalf("owned refusal must fail: %v", err)
						}
					} else if err != nil {
						t.Fatal(err)
					}
					call := map[string]string{"REASSIGNED": "mark-tracked", "RELEASED": "untrack", "CANCELLED": "report"}[kind]
					calls := adapterLog1961(t, log, call)
					if len(calls) != 2 || !strings.Contains(calls[1], "opaque:ours") {
						t.Fatalf("must reach owned change exactly once after foreign: %v", calls)
					}
					if asJSON {
						var dto struct {
							Reconcile struct {
								SkippedForeign              int      `json:"skippedForeign"`
								ForeignExternalIDs          []string `json:"foreignExternalIds"`
								Skipped                     int
								Marked, Untracked, Reported int
								Complete                    bool
								Error                       *string
							}
						}
						if e := json.Unmarshal([]byte(out), &dto); e != nil {
							t.Fatal(e)
						}
						d := dto.Reconcile
						if d.SkippedForeign != 1 || d.Skipped != 1 || len(d.ForeignExternalIDs) != 1 || d.ForeignExternalIDs[0] != "opaque:not-mine" || d.Complete == refuseOwned || (d.Error != nil) != refuseOwned {
							t.Fatalf("foreign skip visible, owned failure preserved: %s", out)
						}
						want := 1
						if refuseOwned {
							want = 0
						}
						if d.Marked+d.Untracked+d.Reported != want {
							t.Fatalf("foreign skip cannot count as a write: %s", out)
						}
					} else if !strings.Contains(stderr, "opaque:not-mine") {
						t.Fatalf("foreign id must be visible in text: %q", stderr)
					}
					store, e := intake.DefaultCursorStore()
					if e != nil {
						t.Fatal(e)
					}
					b, e := os.ReadFile(store.Path)
					if e != nil {
						t.Fatal(e)
					}
					var cursors map[string]string
					if e = json.Unmarshal(b, &cursors); e != nil {
						t.Fatal(e)
					}
					want := "c2"
					if refuseOwned {
						want = "c1"
					}
					if len(cursors) != 1 {
						t.Fatalf("one feed: %s", b)
					}
					for _, got := range cursors {
						if got != want {
							t.Fatalf("cursor %q want %q", got, want)
						}
					}
				})
			}
		}
	}
}

func TestClaimNotMineDoesNotPretendMarked2869(t *testing.T) {
	path, log := fakeAdapter1961(t, "", `echo '{"items":[`+item1961("opaque:owned", "item")+`]}'`, `echo '{"notMine":true}'`)
	responses := map[string]string{"IntakeTasksByExternalIds": held1961(), "IntakeClaimTask": claimed1961("t1", "opaque:owned", "wkr1", "Iris", "", "STARTED")}
	calls, out, _, err := run1961(t, path, responses, "--track", "--json")
	if exitCodeFor(err) != exitcode.Error {
		t.Fatalf("unmarked claim must report error: %v", err)
	}
	if len(opsOf1961(calls, "IntakeClaimTask")) != 1 || len(adapterLog1961(t, log, "mark-tracked")) != 1 {
		t.Fatal("claim/mark must not retry")
	}
	if !strings.Contains(out, `"marked": false`) || !strings.Contains(out, "not its item") {
		t.Fatalf("claim stands but not marked: %s", out)
	}
}
