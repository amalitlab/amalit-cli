package cmd

import (
	"strings"
	"sync"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// amalit-cli#4746 over amalit-server#9754: deleteUser answers PASSKEY_STATE_CHANGED when the account's passkeys changed
// while the request ran (nothing deleted or staged). `user delete` of one's own account sends the same request once more.

const stateChanged4746 = `{"errors":[{"message":"passkeys changed","path":["deleteUser"],"extensions":{"code":"PASSKEY_STATE_CHANGED"}}],"data":null}`

type run4746 struct {
	err    error
	out    string
	errOut string
	ops    int
}

// exec4746 answers the n-th DeleteUser request with answers[n] (the last one repeats) and counts the requests.
func exec4746(t *testing.T, answers []string, args ...string) run4746 {
	t.Helper()
	var mu sync.Mutex
	n := 0
	gql, _ := captureGraphQLFunc(t, func(string) string {
		mu.Lock()
		defer mu.Unlock()
		i := min(n, len(answers)-1)
		n++
		return answers[i]
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(args, "--server", gql.URL))
	err := root.Execute()
	r := run4746{err: err, out: out.String(), ops: n}
	if sb, ok := f.IOStreams.ErrOut.(*strings.Builder); ok {
		r.errOut = sb.String()
	}
	return r
}

const retryLine4746 = "your passkeys changed while the request was running; nothing was deleted; sending the same request once more."

func TestUserDeleteRetriesOncePasskeyStateChanged4746(t *testing.T) {
	r := exec4746(t, []string{stateChanged4746, `{"data":{"deleteUser":true}}`}, "user", "delete", "--yes", "--json")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.ops != 2 || !strings.Contains(r.out, `"deleted":true`) && !strings.Contains(r.out, `"deleted": true`) {
		t.Errorf("ops=%d out=%q: want two requests and a deletion", r.ops, r.out)
	}
	if strings.Count(r.errOut, retryLine4746) != 1 {
		t.Errorf("stderr must carry the retry line once: %q", r.errOut)
	}
}

func TestUserDeleteReportsASecondPasskeyStateChanged4746(t *testing.T) {
	r := exec4746(t, []string{stateChanged4746}, "user", "delete", "--yes", "--json")
	if r.err == nil || exitCodeFor(r.err) != exitcode.Error {
		t.Fatalf("want exit 1, got %v", r.err)
	}
	if r.ops != 2 {
		t.Errorf("exactly two requests, got %d", r.ops)
	}
	if env := renderJSON3315(t, r.err); env["serverCode"] != "PASSKEY_STATE_CHANGED" {
		t.Errorf("the code is reported: %v", env)
	}
	if strings.Count(r.errOut, retryLine4746) != 1 {
		t.Errorf("the retry line once: %q", r.errOut)
	}
}

// Every other answer of the second call is handled as a first call's.
func TestUserDeleteSecondCallAnswersAsAFirstCall4746(t *testing.T) {
	cases := map[string]struct {
		answer string
		exit   int
		want   string
	}{
		"pending passkey act": {`{"errors":[{"message":"confirm","path":["deleteUser"],"extensions":{"code":"PASSKEY_CONFIRMATION_REQUIRED","requestId":"r1","ceremonyUrl":"https://example.com/c/r1"}}],"data":null}`, exitcode.Conflict, "https://example.com/c/r1"},
		"fresh sign-in":       {freshRefusal4489()["DeleteUser"], exitcode.Forbidden, "Nothing was deleted"},
		"cooling off":         {`{"errors":[{"message":"cooling","path":["deleteUser"],"extensions":{"code":"PASSKEY_COOLING_OFF"}}],"data":null}`, exitcode.Forbidden, ""},
		"sole owner":          {`{"errors":[{"message":"sole owner","path":["deleteUser"],"extensions":{"code":"SOLE_ORG_OWNER"}}],"data":null}`, -1, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := exec4746(t, []string{stateChanged4746, c.answer}, "user", "delete", "--yes")
			if r.err == nil || r.ops != 2 {
				t.Fatalf("err=%v ops=%d", r.err, r.ops)
			}
			if c.exit >= 0 && exitCodeFor(r.err) != c.exit {
				t.Errorf("exit %d, want %d (%v)", exitCodeFor(r.err), c.exit, r.err)
			}
			if c.want != "" && !strings.Contains(r.err.Error()+r.out, c.want) {
				t.Errorf("missing %q: %v / %q", c.want, r.err, r.out)
			}
		})
	}
}

// Only that code, at the root of the whole answer, is retried; --user is never retried.
func TestUserDeleteDoesNotRetryOtherShapes4746(t *testing.T) {
	mixed := `{"errors":[{"message":"x","path":["deleteUser"],"extensions":{"code":"PASSKEY_STATE_CHANGED"}},{"message":"y","path":["deleteUser"],"extensions":{"code":"SOLE_ORG_OWNER"}}],"data":null}`
	below := `{"errors":[{"message":"x","path":["deleteUser","state"],"extensions":{"code":"PASSKEY_STATE_CHANGED"}}],"data":null}`
	text := `{"errors":[{"message":"PASSKEY_STATE_CHANGED","path":["deleteUser"],"extensions":{"code":"INTERNAL"}}],"data":null}`
	for name, ans := range map[string]string{"mixed with another code": mixed, "below the mutation": below, "the code only in the message": text} {
		t.Run(name, func(t *testing.T) {
			r := exec4746(t, []string{ans, `{"data":{"deleteUser":true}}`}, "user", "delete", "--yes")
			if r.ops != 1 || r.err == nil || strings.Contains(r.errOut, retryLine4746) {
				t.Errorf("ops=%d err=%v stderr=%q: one request, an error, no retry line", r.ops, r.err, r.errOut)
			}
		})
	}
	t.Run("--user", func(t *testing.T) {
		r := exec4746(t, []string{stateChanged4746, `{"data":{"deleteUser":true}}`}, "user", "delete", "--user", "@old", "--reason", "GDPR", "--yes")
		if r.ops != 1 || r.err == nil || strings.Contains(r.errOut, retryLine4746) {
			t.Errorf("a named deletion is reported, not resent: ops=%d err=%v stderr=%q", r.ops, r.err, r.errOut)
		}
	})
	t.Run("a success is not retried and prints no line", func(t *testing.T) {
		r := exec4746(t, []string{`{"data":{"deleteUser":true}}`}, "user", "delete", "--yes")
		if r.err != nil || r.ops != 1 || r.errOut != "" {
			t.Errorf("err=%v ops=%d stderr=%q", r.err, r.ops, r.errOut)
		}
	})
}

func TestUserDeleteHelpNamesTheRetry4746(t *testing.T) {
	f, _ := testFactory(t)
	del, _, err := NewRootCmd(f).Find([]string{"user", "delete"})
	if err != nil || !strings.Contains(del.Long, "PASSKEY_STATE_CHANGED") {
		t.Fatalf("help: %v", err)
	}
}
