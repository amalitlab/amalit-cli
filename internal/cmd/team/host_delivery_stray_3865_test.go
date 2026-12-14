package team

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type recordingReporter struct {
	mu           sync.Mutex
	errors, logs []string
}

func (r *recordingReporter) Errorf(f string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errors = append(r.errors, fmt.Sprintf(f, a...))
}

func (r *recordingReporter) Logf(f string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, fmt.Sprintf(f, a...))
}

func strayDo(t *testing.T, srv *httptest.Server, method, path, auth, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "stray-sender/1")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

// cli#3865: a request that is not the client under test (it reaches the fake
// when another package's closed port is handed to this server) must not fail
// the test, and must be named; an unmatched operation from the client under
// test must still fail it.
func TestDeliveryFakeToleratesAndNamesAStrayRequest3865(t *testing.T) {
	var mu sync.Mutex
	var calls []deliveryCall
	rep := &recordingReporter{}
	srv := httptest.NewServer(deliveryHandler(rep, &mu, &calls, map[string][]string{}))
	defer srv.Close()

	strays := []struct{ name, method, path, auth, body string }{
		{"GET root", http.MethodGet, "/", "", ""},
		{"GET graphql", http.MethodGet, "/graphql", "Bearer hk_host_key", ""},
		{"POST elsewhere", http.MethodPost, "/other", "Bearer hk_host_key", `{"operationName":"X"}`},
		{"POST graphql without the key", http.MethodPost, "/graphql", "", `{}`},
		{"POST graphql with another key", http.MethodPost, "/graphql", "Bearer someone-else", `{}`},
	}
	for _, s := range strays {
		resp := strayDo(t, srv, s.method, s.path, s.auth, s.body)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", s.name, resp.StatusCode)
		}
	}
	if len(rep.errors) != 0 {
		t.Errorf("a stray request must not fail the test; got %v", rep.errors)
	}
	if len(calls) != 0 {
		t.Errorf("a stray request is not a call of the client under test; got %v", calls)
	}
	if len(rep.logs) != len(strays) {
		t.Fatalf("each stray request must be logged once; got %v", rep.logs)
	}
	for _, want := range []string{"GET", "/graphql", "stray-sender/1"} {
		if !strings.Contains(strings.Join(rep.logs, "\n"), want) {
			t.Errorf("the log must name %q; got %v", want, rep.logs)
		}
	}
}

func TestDeliveryFakeStillFailsAnUnmatchedOperationFromTheClient3865(t *testing.T) {
	var mu sync.Mutex
	var calls []deliveryCall
	rep := &recordingReporter{}
	srv := httptest.NewServer(deliveryHandler(rep, &mu, &calls, map[string][]string{}))
	defer srv.Close()

	strayDo(t, srv, http.MethodPost, "/graphql", "Bearer hk_host_key", `{"operationName":"Nope"}`)
	if len(rep.errors) != 1 || !strings.Contains(rep.errors[0], `unexpected operation "Nope"`) {
		t.Errorf("an unmatched operation from the client must fail the test; got %v", rep.errors)
	}
	if len(calls) != 1 {
		t.Errorf("the client's request is recorded; got %v", calls)
	}
}
