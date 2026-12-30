package team

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostcred"
)

// cli#3603: readPlatform says "needs V1" for schema skew. A 5xx carrying the
// same validation-shaped envelope is not skew: it is a failed read, retried by
// a start like any other transient one, and the "needs V1" sentence is not said.
func TestReadPlatformA5xxValidationEnvelopeIsNotNeedsV1(t *testing.T) {
	const body = `{"errors":[{"message":"Cannot query field \"hostSetup\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for _, tc := range []struct {
		status    int
		wantV1    bool
		wantExit  int
		wantTrans bool
	}{
		{503, false, exitcode.Error, true},
		{400, true, exitcode.Error, false}, // the guard against over-fixing: skew still says it
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(body))
		}))
		h := platformHost{entry: hostcred.Entry{HostID: "h1", AppID: "a1"}, client: graphql.NewClient(srv.URL, srv.Client())}
		_, err := readPlatform(context.Background(), h)
		srv.Close()
		if err == nil {
			t.Fatalf("%d: want an error", tc.status)
		}
		if got := strings.Contains(err.Error(), platformNeedsV1); got != tc.wantV1 {
			t.Errorf("%d: needs-V1 sentence = %v, want %v: %v", tc.status, got, tc.wantV1, err)
		}
		var transient errTransientStart
		if got := errors.As(err, &transient); got != tc.wantTrans {
			t.Errorf("%d: transient = %v, want %v: %v", tc.status, got, tc.wantTrans, err)
		}
		if got := exitcode.FromError(err); got != tc.wantExit {
			t.Errorf("%d: exit = %d, want %d: %v", tc.status, got, tc.wantExit, err)
		}
	}
}

// realGraphQLError is the raw error genqlient builds for a server answering
// status with body.
func realGraphQLError3603(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	var data struct{}
	err := graphql.NewClient(srv.URL, srv.Client()).MakeRequest(context.Background(),
		&graphql.Request{OpName: "Probe", Query: "query Probe { __typename }"}, &graphql.Response{Data: &data})
	if err == nil {
		t.Fatal("want an error")
	}
	return err
}

// stallLadder falls back to an older document on schema skew only.
func TestStallLadderDoesNotFallBackOnA5xx3603(t *testing.T) {
	const body = `{"errors":[{"message":"Cannot query field \"relaunchAlarmMinutes\" on type \"AgentTaskStallSchedule\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	for _, tc := range []struct {
		status     int
		wantLegacy bool
	}{{503, false}, {400, true}} {
		raw := realGraphQLError3603(t, tc.status, body)
		legacyCalls := 0
		wantCalls := 0
		if tc.wantLegacy {
			wantCalls = 1
		}
		got, err := stallLadder(
			func() (stallAnswer, error) { return stallAnswer{}, raw },
			func() (stallAnswer, error) { return stallAnswer{}, raw },
			func() (stallAnswer, error) { t.Fatal("the skew names another field"); return stallAnswer{}, nil },
			func() (stallAnswer, error) { legacyCalls++; return stallAnswer{relaunch: &legacyCalls}, nil },
			false, false, false,
			func(e error) error { return e },
		)
		usedLegacy := got.relaunch != nil
		if usedLegacy != tc.wantLegacy || legacyCalls != wantCalls {
			t.Errorf("%d: legacy used = %v (calls %d), want %v", tc.status, usedLegacy, legacyCalls, tc.wantLegacy)
		}
		if !tc.wantLegacy && err == nil {
			t.Errorf("%d: the 5xx must be returned, not swallowed", tc.status)
		}
	}
}

// cli#4692: a suspended account at the platform read is neither a fatal refusal (exit 8 ends a start) nor a plain
// transient one retried every 5 seconds: it is a start that waits, no faster than once a minute.
func TestReadPlatformASuspensionIsATransientStartThatWaitsAMinute4692(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"errors":[{"message":"denied","extensions":{"code":"ACCOUNT_SUSPENDED"}}]}`))
	}))
	defer srv.Close()
	h := platformHost{entry: hostcred.Entry{HostID: "h1", AppID: "a1"}, client: graphql.NewClient(srv.URL, srv.Client())}
	_, got := readPlatform(context.Background(), h)
	var transient errTransientStart
	if !errors.As(got, &transient) {
		t.Fatalf("a suspension at start must be retried, not end the host: %v", got)
	}
	if !strings.Contains(strings.ToLower(got.Error()), "suspended") {
		t.Errorf("the start says why it waits: %v", got)
	}
	if d := platformStartBackoffFor(1, got); d < time.Minute {
		t.Errorf("the first wait is %v, want at least 1m", d)
	}
}
