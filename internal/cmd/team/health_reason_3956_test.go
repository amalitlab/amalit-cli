package team

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3956: the sweep's failure line names the step that failed and, when the
// server sent an extensions.code on the CLI's fixed list, that code. Nothing
// else of the cause is printed. Every case plants PRIVATE_SCREEN or the host
// key in the cause; the fixture checks stdout and stderr for both, and
// health3956Check the error.

const health3956OwnState = `{"hostId":"own"}`

func health3956Line(reason string) string {
	return "health sweep failed at " + reason + "; no screen text or key is included in this diagnostic"
}

func health3956Check(t *testing.T, err error, exit int, reason string) {
	t.Helper()
	if err == nil || exitcode.FromError(err) != exit {
		t.Fatalf("exit %d (err %v), want %d", exitcode.FromError(err), err, exit)
	}
	for _, planted := range []string{"PRIVATE_SCREEN", "SYNTHETIC_HOST_KEY_1181"} {
		if strings.Contains(fmt.Sprintf("%v %+v", err, err), planted) {
			t.Fatalf("planted text in the error: %v", err)
		}
	}
	if err.Error() != health3956Line(reason) {
		t.Fatalf("line %q\nwant %q", err.Error(), health3956Line(reason))
	}
}

// health3956Refusal is one GraphQL error whose message carries the planted
// screen text and key; code "" sends no extensions.
func health3956Refusal(code string) string {
	ext := ""
	if code != "" {
		ext = fmt.Sprintf(`,"extensions":{"code":%q}`, code)
	}
	return `{"errors":[{"message":"got invalid value PRIVATE_SCREEN SYNTHETIC_HOST_KEY_1181 FORBIDDEN multiple_terminals"` + ext + `}],"data":null}`
}

func TestHealth3956ServerStepsNameStepAndListedCode(t *testing.T) {
	cases := []struct {
		name, body string
		exit       int
		code       string // "" = the step alone
	}{
		{"unauthenticated", health3956Refusal("UNAUTHENTICATED"), 3, "UNAUTHENTICATED"},
		{"forbidden", health3956Refusal("FORBIDDEN"), 8, "FORBIDDEN"},
		{"key is not a host's", health3956Refusal("HOST_KEY_REQUIRED"), 8, "HOST_KEY_REQUIRED"},
		{"key lacks the scope", health3956Refusal("APP_KEY_SCOPE_REQUIRED"), 8, "APP_KEY_SCOPE_REQUIRED"},
		{"key sent a session", health3956Refusal("APP_KEY_SESSION_BOUND"), 1, "APP_KEY_SESSION_BOUND"},
		{"app not found", health3956Refusal("APP_NOT_FOUND"), 1, "APP_NOT_FOUND"},
		{"bad input", health3956Refusal("BAD_USER_INPUT"), 1, "BAD_USER_INPUT"},
		{"validation", health3956Refusal("GRAPHQL_VALIDATION_FAILED"), 1, "GRAPHQL_VALIDATION_FAILED"},
		{"auth store busy", health3956Refusal("AUTH_STORE_BUSY"), 1, "AUTH_STORE_BUSY"},
		{"internal", health3956Refusal("INTERNAL_SERVER_ERROR"), 1, "INTERNAL_SERVER_ERROR"},
		// The message holds a listed code and a terminal reason; neither is read.
		{"no code", health3956Refusal(""), 1, ""},
		{"unlisted code", health3956Refusal("PRIVATE_SCREEN"), 1, ""},
		{"terminal reason as code", health3956Refusal("multiple_terminals"), 1, ""},
		{"listed code in other case", health3956Refusal("forbidden"), 1, ""},
		{"code with text after it", health3956Refusal("FORBIDDEN PRIVATE_SCREEN"), 1, ""},
		// The code named is the first coded error's, the one --json calls serverCode.
		{"unlisted before listed", `{"errors":[{"message":"PRIVATE_SCREEN","extensions":{"code":"PRIVATE_SCREEN"}},{"message":"x","extensions":{"code":"FORBIDDEN"}}],"data":null}`, 1, ""},
		{"no code before listed", `{"errors":[{"message":"PRIVATE_SCREEN"},{"message":"PRIVATE_SCREEN","extensions":{"code":"FORBIDDEN"}}],"data":null}`, 1, "FORBIDDEN"},
	}
	for _, step := range []string{"registrations", "store_terminals"} {
		for _, tc := range cases {
			t.Run(step+"/"+tc.name, func(t *testing.T) {
				store, registrations, writes := tc.body, "", 1
				if step == "registrations" {
					store, registrations, writes = health2063OK, tc.body, 0
				}
				_, n, _, err := health1181RunFixture(t, store, 0, true, registrations, health1181Status, health3956OwnState)
				if n != writes {
					t.Fatalf("writes %d, want %d", n, writes)
				}
				reason := step
				if tc.code != "" {
					reason += " (" + tc.code + ")"
				}
				health3956Check(t, err, tc.exit, reason)
			})
		}
	}
}

// What the deployed server answers when a batch carries an enum value it does
// not know (cli#3694's case): the concealed message with BAD_USER_INPUT.
func TestHealth3956ConcealedBatchRejectionNamesTheCode(t *testing.T) {
	_, _, _, err := health1181Run(t, "CONCEALED_ALWAYS", 0)
	health3956Check(t, err, 1, "store_terminals (BAD_USER_INPUT)")
}

func TestHealth3956NoAnswerNamesTheStepAlone(t *testing.T) {
	_, _, _, err := health1181Run(t, "DROP", 0)
	health3956Check(t, err, 7, "store_terminals")
}

func TestHealth3956HostConfigNamesItsStep(t *testing.T) {
	var dir string
	seed := health1181Seed
	t.Cleanup(func() { health1181Seed = seed })
	health1181Seed = func(d string) {
		dir = d
		// The key cannot be read: the cause names the file's path.
		if err := os.Remove(filepath.Join(d, "key")); err != nil {
			t.Fatal(err)
		}
	}
	_, n, _, err := health1181Run(t, health2063OK, 0)
	if n != 0 {
		t.Fatalf("writes %d", n)
	}
	health3956Check(t, err, 3, "host_config")
	if strings.Contains(err.Error(), dir) {
		t.Fatalf("the cause's text is in the line: %v", err)
	}
}

// The cause is not on the chain either, where a later %w or an errors.As could
// reach its text.
func TestHealth3956CauseIsNotOnTheChain(t *testing.T) {
	cause := errors.New("PRIVATE_SCREEN SYNTHETIC_HOST_KEY_1181")
	for _, err := range []error{cause, exitcode.New(exitcode.Forbidden, cause)} {
		got := healthSafeError(healthStepStoreTerminals, err)
		health3956Check(t, got, exitcode.FromError(err), "store_terminals")
		if errors.Is(got, cause) {
			t.Fatalf("the cause is on the chain of %v", got)
		}
	}
}
