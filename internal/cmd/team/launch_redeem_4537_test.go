package team

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

type noDial4537 struct{ dialed *int }

func (n noDial4537) RoundTrip(*http.Request) (*http.Response, error) {
	*n.dialed++
	return nil, errors.New("dialed")
}

// Condition 2: the grant is a credential and rides only where a token would: never over plain http to a server that is not
// loopback. The check is the redeem's own, so it is measured on the redeem alone, before any request.
func TestRedeemRefusesPlainHTTPBeforeAnyRequest4537(t *testing.T) {
	t.Setenv(sessioncred.EnvHostID, "host-1")
	dialed := 0
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, ServerFlag: "http://198.51.100.7:8080", HTTPClient: &http.Client{Transport: noDial4537{&dialed}}}
	_, err := redeemLaunchStart(context.Background(), f, "grant-SECRET", &gen.SessionInput{Id: "s1"})
	if err == nil || !strings.Contains(err.Error(), "refusing to send credentials") {
		t.Fatalf("want the secure-URL refusal, got %v", err)
	}
	if dialed != 0 {
		t.Errorf("a request left the process: %d", dialed)
	}
	if strings.Contains(err.Error(), "grant-SECRET") {
		t.Errorf("the grant is in the error: %v", err)
	}
}

// The loginless gate, negative side: each condition alone turns it off, and the denied client never answers success.
func TestCanRedeemWithoutLoginNeedsEveryCondition4537(t *testing.T) {
	signedOut := exitcode.New(exitcode.AuthRequired, errors.New("not signed in"))
	cases := []struct {
		name    string
		grant   string
		worker  string
		host    string
		err     error
		allowed bool
	}{
		{"all conditions", "g", "", "host-1", signedOut, true},
		{"no grant", "", "", "host-1", signedOut, false},
		{"a worker already named", "g", "w1", "host-1", signedOut, false},
		{"no host id", "g", "", "", signedOut, false},
		{"another failure than a missing login", "g", "", "host-1", errors.New("boom"), false},
		{"a refusal of the stored login", "g", "", "host-1", exitcode.New(exitcode.Forbidden, errors.New("no")), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(sessioncred.EnvHostID, c.host)
			if got := canRedeemWithoutLogin(c.grant, c.worker, c.err); got != c.allowed {
				t.Errorf("got %v, want %v", got, c.allowed)
			}
		})
	}
}

func TestDeniedClientNeverAnswersSuccess4537(t *testing.T) {
	want := errors.New("not signed in")
	if err := (deniedClient{err: want}).MakeRequest(context.Background(), nil, nil); !errors.Is(err, want) {
		t.Errorf("a denied client must answer with its error, got %v", err)
	}
}

// After a redeem the rest of the bind goes on the credential only when the server accepted it; with no login to fall back on,
// every unusable answer ends the bind naming the bound session, and a client with a login carries on as a plain start.
func TestSessionClientAfterRedeemUnusableAnswers4537(t *testing.T) {
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, ServerFlag: "https://h.invalid", HTTPClient: &http.Client{}}
	cred := "hdr_wsc_OKCREDENTIAL"
	answer := func(c *string, accepted bool) *gen.StartTeamSessionResponse {
		return &gen.StartTeamSessionResponse{StartSession: &gen.StartTeamSessionStartSession{TeamSessionFields: gen.TeamSessionFields{Id: "s-9"}, Credential: c, CredentialAccepted: accepted}}
	}
	bad := "not-a-credential"
	for name, resp := range map[string]*gen.StartTeamSessionResponse{
		"not accepted": answer(&cred, false), "no credential": answer(nil, true), "not a credential": answer(&bad, true), "no session": nil,
	} {
		_, err := sessionClientAfterRedeem(f, resp, deniedClient{err: errors.New("x")})
		if err == nil || (resp != nil && !strings.Contains(err.Error(), "s-9")) {
			t.Errorf("%s: with no login the bind must end with an error naming the session, got %v", name, err)
		}
		with := &http2Stub{noDial4537{new(int)}}
		c, err := sessionClientAfterRedeem(f, resp, with)
		if err != nil || c != graphql.Client(with) {
			t.Errorf("%s: a client with a login must carry on with the client it had, got %v %v", name, c, err)
		}
	}
	if c, err := sessionClientAfterRedeem(f, answer(&cred, true), deniedClient{err: errors.New("x")}); err != nil || c == nil {
		t.Errorf("an accepted credential must carry the bind: %v", err)
	}
}

type http2Stub struct{ noDial4537 }

func (h *http2Stub) MakeRequest(context.Context, *graphql.Request, *graphql.Response) error {
	return nil
}

// An empty answer (no session id) with no login says so, with no session named and no empty `--session` in the message.
func TestSessionClientAfterRedeemEmptyAnswerMessage4537(t *testing.T) {
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, ServerFlag: "https://h.invalid", HTTPClient: &http.Client{}}
	for name, resp := range map[string]*gen.StartTeamSessionResponse{"nil": nil, "empty id": {StartSession: &gen.StartTeamSessionStartSession{}}} {
		_, err := sessionClientAfterRedeem(f, resp, deniedClient{err: errors.New("x")})
		if err == nil || !strings.Contains(err.Error(), "answered no session") || strings.Contains(err.Error(), "--session") {
			t.Errorf("%s: want the no-session message, got %v", name, err)
		}
	}
}

// The two ways the credential client cannot be built (no server named; a server the credential may not be sent to) take the
// "unusable" branch: with no login the bind ends naming the session, with a login it carries on with the client it had.
func TestSessionClientAfterRedeemWhenTheClientCannotBeBuilt4537(t *testing.T) {
	io, _, _ := output.Test()
	cred := "hdr_wsc_OKCREDENTIAL"
	resp := &gen.StartTeamSessionResponse{StartSession: &gen.StartTeamSessionStartSession{TeamSessionFields: gen.TeamSessionFields{Id: "s-9"}, Credential: &cred, CredentialAccepted: true}}
	noServer := &cmdutil.Factory{IOStreams: io, ConfigFn: func() (*config.Config, error) { return nil, errors.New("no config") }}
	plainHTTP := &cmdutil.Factory{IOStreams: io, ServerFlag: "http://198.51.100.7:8080", HTTPClient: &http.Client{}}
	withLogin := &http2Stub{noDial4537{new(int)}}
	for name, f := range map[string]*cmdutil.Factory{"no server": noServer, "plain http server": plainHTTP} {
		if _, err := sessionClientAfterRedeem(f, resp, deniedClient{err: errors.New("x")}); err == nil || !strings.Contains(err.Error(), "s-9") {
			t.Errorf("%s, no login: want an error naming the session, got %v", name, err)
		}
		c, err := sessionClientAfterRedeem(f, resp, withLogin)
		if err != nil || c != graphql.Client(withLogin) {
			t.Errorf("%s, with a login: want the client it had, got %v %v", name, c, err)
		}
	}
}
