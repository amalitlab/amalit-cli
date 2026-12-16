package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hadron-cli#4064: `reset-context` named every failed worker lookup "the worker memory could not be read" and
// dropped the error, so a 503 or a busy server read like a fault in the worker's own memory. The three stub answers
// of the issue's table: a transport failure and a busy server are named as such and said to be safe to retry; a
// missing worker keeps its own text. Status, exit code and the best-effort checkpoint clear do not change.

const memoryUnreadable4064 = "the worker memory could not be read"

// getWorkerServer4064 answers GetWorker with answer (a status and body) and everything else with an empty success.
func getWorkerServer4064(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.OperationName == "GetWorker" {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestResetContextNamesWhyTheWorkerLookupFailed4064(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		want         []string // all must appear in the reason
		retry        bool
		notMemoryTxt bool
	}{
		{"503", 503, "upstream unavailable", []string{"worker lookup failed", "503"}, true, true},
		{"busy", 200, `{"errors":[{"message":"busy","extensions":{"code":"TEAM_READ_BUSY","retryable":true}}]}`, []string{"worker lookup failed", "TEAM_READ_BUSY"}, true, true},
		{"refused", 200, `{"errors":[{"message":"no access","extensions":{"code":"FORBIDDEN"}}]}`, []string{"worker lookup failed", "FORBIDDEN"}, false, true},
		{"missing worker", 200, `{"data":{"worker":null}}`, []string{memoryUnreadable4064}, false, false},
		{"empty memory id", 200, `{"data":{"worker":{"id":"wkr1","memoryId":""}}}`, []string{memoryUnreadable4064}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bindWorktree(t)
			s := getWorkerServer4064(t, tc.status, tc.body)
			out, err := runResetContext(t, s.URL, "--json")
			if err != nil {
				t.Fatalf("reset-context keeps exit 0 on a failed lookup: %v", err)
			}
			var d resetContextDTO
			if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "failed" || d.Reason == nil {
				t.Fatalf("want a failed receipt with a reason, got %s (%v)", out, e)
			}
			// "Safe to retry" is a claim about what the failed run did: it wrote no node and no claim, and ended nothing.
			if d.Node != nil || d.Claim != "none" || d.Relaunch != "none" || d.Exit != "none" {
				t.Errorf("a failed lookup writes and ends nothing: %s", out)
			}
			for _, w := range tc.want {
				if !strings.Contains(*d.Reason, w) {
					t.Errorf("reason %q lacks %q", *d.Reason, w)
				}
			}
			if got := strings.Contains(*d.Reason, "safe to retry"); got != tc.retry {
				t.Errorf("reason %q: says safe to retry = %v, want %v", *d.Reason, got, tc.retry)
			}
			if tc.notMemoryTxt && strings.Contains(*d.Reason, memoryUnreadable4064) {
				t.Errorf("a server failure must not read as a memory fault: %q", *d.Reason)
			}
		})
	}
}

// The status, the exit code and the best-effort checkpoint clear stay as they were: a failed lookup still clears an
// earlier registration, and the receipt is one failed line, exit 0.
func TestResetContextStillClearsTheCheckpointAfterAFailedLookup4064(t *testing.T) {
	bindWorktree(t)
	var ops []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		ops = append(ops, req.OperationName)
		if req.OperationName == "GetWorker" {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"registerSessionCheckpoint":true}}`))
	}))
	defer s.Close()
	out, err := runResetContext(t, s.URL, "--json")
	if err != nil {
		t.Fatalf("exit stays 0: %v", err)
	}
	var d struct {
		Status, Handover string
	}
	if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "failed" || d.Handover != "cleared" {
		t.Fatalf("want failed/cleared, got %s (%v)", out, e)
	}
	if n := strings.Count(strings.Join(ops, ","), "RegisterSessionCheckpoint"); n != 1 {
		t.Errorf("the clear is sent once: %v", ops)
	}
}
