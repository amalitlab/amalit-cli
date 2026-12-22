package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// runWire sends one document and returns MapError of the failure.
func runWire(t *testing.T, doc string, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	client, err := NewClient(srv.URL, "", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	var data struct{}
	err = client.MakeRequest(context.Background(), &graphql.Request{Query: doc, OpName: "Q"}, &graphql.Response{Data: &data})
	if err == nil {
		t.Fatal("expected an error")
	}
	return MapError(err)
}

// IsUnknownOutcome is the one predicate for "the write may have committed":
// no answer (exit 7) or an internal fault on a sent mutation (cli#4331).
func TestIsUnknownOutcome4331(t *testing.T) {
	const mut = "mutation Q { x }"
	const qry = "query Q { x }"
	if IsUnknownOutcome(nil) {
		t.Error("nil is not an unknown outcome")
	}
	if !IsUnknownOutcome(runWire(t, mut, 500, faultBody)) {
		t.Error("an internal fault on a mutation is unknown")
	}
	if IsUnknownOutcome(runWire(t, qry, 500, faultBody)) {
		t.Error("an internal fault on a query is not unknown")
	}
	if !IsUnknownOutcome(runWire(t, mut, 502, "bad gateway")) {
		t.Error("a gateway 5xx on a mutation (exit 7) is unknown")
	}
	if IsUnknownOutcome(runWire(t, mut, 200, `{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`)) {
		t.Error("a refusal is not unknown")
	}
	if IsUnknownOutcome(exitcode.New(exitcode.Error, errors.New("plain"))) {
		t.Error("a plain exit 1 is not unknown")
	}
}

// UnknownOutcomeCause is the text a command wraps in its own unknown-outcome
// wording: the unmarked fault message, so the shared sentence is not doubled.
func TestUnknownOutcomeCause4331(t *testing.T) {
	mapped := runWire(t, "mutation Q { x }", 500, faultBody)
	got := UnknownOutcomeCause(mapped)
	if got != InternalFaultMessage("r-123") || strings.Contains(got, "may have been applied") {
		t.Errorf("want the unmarked fault message, got %q", got)
	}
	plain := runWire(t, "mutation Q { x }", 502, "bad gateway")
	if UnknownOutcomeCause(plain) != plain.Error() {
		t.Errorf("a non-fault keeps its own text: %q", UnknownOutcomeCause(plain))
	}
}

// The sentence printed ALONE (a stderr line, or after the HTTP body) is a
// sentence: it starts with a capital (cli#4331).
func TestOutcomeUnknownNoteIsCapitalised4331(t *testing.T) {
	if OutcomeUnknownNote != "The "+strings.TrimPrefix(OutcomeUnknownSentence, "the ") {
		t.Errorf("note %q is not the sentence capitalised", OutcomeUnknownNote)
	}
}

// envelopeHasInternalFault and RawResult.UnknownOutcome judge the first
// substantive error by one shared rule.
func TestEnvelopeFirstErrorRule4331(t *testing.T) {
	cases := map[string]bool{
		`{"errors":[{"message":"x","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`:                                      true,
		`{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}},{"extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`: false,
		`{"errors":[{"message":""},{"message":"x","extensions":{"code":"INTERNAL_SERVER_ERROR"}}]}`:                       true,
		`{"errors":[]}`: false,
		`not json`:      false,
	}
	for body, want := range cases {
		if got := envelopeHasInternalFault([]byte(body)); got != want {
			t.Errorf("%s: got %v want %v", body, got, want)
		}
	}
}
