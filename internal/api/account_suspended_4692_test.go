package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4692 (amalit-server#9623, cor:urn:010:06 "Suspending a person"): a suspended person's sessions, keys and
// workers get HTTP 403 with the code ACCOUNT_SUSPENDED on every call. The CLI says so, in one place, with exit 8
// (Forbidden) and the code in --json; it never points at signing in, which is refused too.

func suspended4692() error {
	return &graphql.HTTPError{StatusCode: 403, Response: graphql.Response{Errors: gqlerror.List{{
		Message: "account suspended", Extensions: map[string]any{"code": "ACCOUNT_SUSPENDED"}}}}}
}

func TestSuspendedAccountIsExit8WithItsOwnText4692(t *testing.T) {
	for name, raw := range map[string]error{"403 envelope": suspended4692(), "bare gql error": gqlErr("ACCOUNT_SUSPENDED")} {
		mapped := MapError(raw)
		if got := exitcode.FromError(mapped); got != exitcode.Forbidden {
			t.Errorf("%s: exit %d, want %d", name, got, exitcode.Forbidden)
		}
		msg := strings.ToLower(mapped.Error())
		for _, want := range []string{"suspended", "lifted"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: %q lacks %q", name, mapped.Error(), want)
			}
		}
		// cli#4704: nothing the CLI cannot check (the server's data, who can lift it).
		for _, claim := range []string{"deleted", "administrator", "works again"} {
			if strings.Contains(msg, claim) {
				t.Errorf("%s: %q claims %q, which the CLI cannot check", name, mapped.Error(), claim)
			}
		}
		for _, bad := range []string{"sign in", "log in", "login", "signed in"} {
			if strings.Contains(msg, bad) {
				t.Errorf("%s: %q suggests signing in (%q)", name, mapped.Error(), bad)
			}
		}
	}
}

func TestSuspendedAccountKeepsItsCodeForJSON4692(t *testing.T) {
	for name, mapped := range map[string]error{"MapError": MapError(suspended4692()), "MapErrorKeepingCode": MapErrorKeepingCode(suspended4692())} {
		var coded interface{ ServerCode() string }
		if !errors.As(mapped, &coded) || coded.ServerCode() != "ACCOUNT_SUSPENDED" {
			t.Errorf("%s: serverCode not carried to the --json envelope", name)
		}
	}
}

func TestSuspendedAccountIsRecognisedThroughWrappers4692(t *testing.T) {
	mapped := MapError(suspended4692())
	if !IsAccountSuspended(mapped) || !IsAccountSuspended(exitcode.New(exitcode.Error, mapped)) {
		t.Fatal("a mapped suspension must be recognisable from the error a command or poller step holds")
	}
	for _, other := range []error{gqlErr("FORBIDDEN"), gqlErr("UNAUTHENTICATED"), nil} {
		if IsAccountSuspended(MapError(other)) {
			t.Errorf("%v read as a suspension", other)
		}
	}
}

func TestForbiddenAndUnauthenticatedKeepTodaysExitAndText4692(t *testing.T) {
	for code, want := range map[string]int{"FORBIDDEN": exitcode.Forbidden, "UNAUTHENTICATED": exitcode.AuthRequired} {
		mapped := MapError(gqlErr(code))
		if got := exitcode.FromError(mapped); got != want {
			t.Errorf("%s: exit %d, want %d", code, got, want)
		}
		if strings.Contains(strings.ToLower(mapped.Error()), "suspended") {
			t.Errorf("%s: %q says suspended", code, mapped.Error())
		}
	}
}
