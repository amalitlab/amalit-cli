package cmd

import (
	"fmt"
	"testing"
)

// cli#3764: a bound worker's verdict withdrawal carries the worker session, so the server acts on and
// records the worker, not the person holding it. Both documents, both command spellings.

var prWithdrawForms3764 = []struct {
	op    string
	extra []string
}{
	{"PRWithdraw", nil},
	{"PRWithdrawInstructed", []string{"--instruction", "task:task9"}},
}

func runWithdraw3764(t *testing.T, group, op, reply string, bound bool, extra []string) (*[]attnCall, error) {
	t.Helper()
	if bound {
		writeTeamBinding(t)
	} else {
		teamGitDir(t)
	}
	srv, calls := attnServer(t, map[string]string{op: reply, "TeamAppIdentity": teamAppIdentityJSON})
	if bound {
		setTeamBindingServer(t, srv.URL)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	args := []string{group, "pr", "withdraw", prWithdrawTask3006, "--head", prHead1664, "--json", "--server", srv.URL, "--app", "capp100000000000000000000"}
	root.SetArgs(append(args, extra...))
	return calls, root.Execute()
}

// checkWithdrawCalls3764 requires exactly one withdraw call carrying want, and no session on any other call.
func checkWithdrawCalls3764(t *testing.T, calls *[]attnCall, op, want string) {
	t.Helper()
	n := 0
	for _, call := range *calls {
		expect := ""
		if call.Op == op {
			n++
			expect = want
		}
		if call.Session != expect {
			t.Errorf("%s session=%q want %q", call.Op, call.Session, expect)
		}
	}
	if n != 1 {
		t.Fatalf("want one %s call, got %+v", op, *calls)
	}
}

func TestPRWithdrawCarriesTheBoundWorkerSession3764(t *testing.T) {
	for _, group := range []string{"coding", "team"} {
		for _, form := range prWithdrawForms3764 {
			for _, bound := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/bound=%t", group, form.op, bound), func(t *testing.T) {
					calls, err := runWithdraw3764(t, group, form.op, prWithdrawReply3006, bound, form.extra)
					if err != nil {
						t.Fatal(err)
					}
					want := ""
					if bound {
						want = "s-new"
					}
					checkWithdrawCalls3764(t, calls, form.op, want)
				})
			}
		}
	}
}

// The refusal the session can bring (the worker's role is not listed) is final: one call, with the
// session, and never a second one as the person.
func TestPRWithdrawRefusalIsNeverResentWithoutTheSession3764(t *testing.T) {
	const refused = `{"errors":[{"message":"refused","extensions":{"code":"REVIEW_WITHDRAW_FORBIDDEN"}}],"data":null}`
	for _, group := range []string{"coding", "team"} {
		for _, form := range prWithdrawForms3764 {
			t.Run(group+"/"+form.op, func(t *testing.T) {
				calls, err := runWithdraw3764(t, group, form.op, refused, true, form.extra)
				if err == nil {
					t.Fatal("want the refusal")
				}
				checkWithdrawCalls3764(t, calls, form.op, "s-new")
				for _, call := range *calls {
					if call.Op != form.op && (call.Op == "PRWithdraw" || call.Op == "PRWithdrawInstructed") {
						t.Errorf("the refused withdraw was retried as %s", call.Op)
					}
				}
			})
		}
	}
}
