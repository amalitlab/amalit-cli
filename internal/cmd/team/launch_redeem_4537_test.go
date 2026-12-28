package team

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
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
