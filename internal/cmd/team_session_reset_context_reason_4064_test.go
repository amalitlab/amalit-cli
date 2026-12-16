package cmd

import (
	"encoding/json"
	"net"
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
		name               string
		status             int
		body               string
		want               []string // all must appear in the reason
		retry              bool
		mustNotBlameMemory bool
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
			if tc.retry && !strings.Contains(*d.Reason, "no node, claim or stamp was written") {
				t.Errorf("the retry promise says what was and was not written: %q", *d.Reason)
			}
			if tc.mustNotBlameMemory && strings.Contains(*d.Reason, memoryUnreadable4064) {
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

// A request that got no answer at all has neither a server code nor an HTTP status: the reason still names the
// cause (the dropped connection, the unreachable server), never "no server code", and says a retry is safe. The
// closed server and the dropped connection are two different transport shapes (blind F1/F2).
func TestResetContextNamesATransportFailureOfTheWorkerLookup4064(t *testing.T) {
	dropped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var req struct {
			OperationName string `json:"operationName"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.OperationName != "GetWorker" {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close() // the answer never comes
		}
	}))
	defer dropped.Close()
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	// FORCED (hadron-cli#4094): another listener takes the freed port and answers.
	ln, err := net.Listen("tcp", closed.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	taker := &http.Server{Handler: getWorkerServer4064(t, 200, `{"data":{"worker":{"id":"wkr1","memoryId":"mem1"}}}`).Config.Handler}
	go func() { _ = taker.Serve(ln) }()
	t.Cleanup(func() { _ = taker.Close() })

	cases := []struct{ name, url, want string }{
		{"dropped connection", dropped.URL, "connection dropped"},
		{"unreachable server", closedURL, "could not reach the server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bindWorktree(t)
			out, err := runResetContext(t, tc.url, "--json")
			if err != nil {
				t.Fatalf("exit stays 0: %v", err)
			}
			var d resetContextDTO
			if e := json.Unmarshal([]byte(out), &d); e != nil || d.Status != "failed" || d.Reason == nil {
				t.Fatalf("want a failed receipt with a reason, got %s (%v)", out, e)
			}
			r := *d.Reason
			if !strings.Contains(r, "worker lookup failed") || !strings.Contains(r, tc.want) || !strings.Contains(r, "safe to retry") {
				t.Errorf("reason %q must name the lookup, the cause %q and a safe retry", r, tc.want)
			}
			if strings.Contains(r, "no server code") || strings.Contains(r, memoryUnreadable4064) {
				t.Errorf("a transport failure loses its cause or blames the memory: %q", r)
			}
		})
	}
}

// A malformed code is rejected whole, never stripped into something code-shaped (local F3), and an answer that is
// neither GraphQL nor an HTTP failure still says what it was.
func TestResetContextRejectsAMalformedServerCode4064(t *testing.T) {
	bindWorktree(t)
	s := getWorkerServer4064(t, 200, `{"errors":[{"message":"x","extensions":{"code":"secret prose Here"}}]}`)
	out, err := runResetContext(t, s.URL, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d resetContextDTO
	if e := json.Unmarshal([]byte(out), &d); e != nil || d.Reason == nil || strings.Contains(*d.Reason, "secret") || strings.Contains(*d.Reason, "(H)") || !strings.Contains(*d.Reason, "without a usable code") {
		t.Errorf("a malformed code is not echoed or stripped: %s (%v)", out, e)
	}
	html := getWorkerServer4064(t, 200, `<html>oops</html>`)
	htmlOut, err := runResetContext(t, html.URL, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var h resetContextDTO
	if e := json.Unmarshal([]byte(htmlOut), &h); e != nil || h.Reason == nil || !strings.Contains(*h.Reason, "could not use") {
		t.Errorf("a 200 HTML answer is named as unusable: %s (%v)", htmlOut, e)
	}
}

// The server code keeps its case (blind F3): a lowercase or mixed-case code is named as sent, within the cap.
func TestResetContextKeepsTheCaseOfAServerCode4064(t *testing.T) {
	for _, code := range []string{"not_found", "Forbidden"} {
		t.Run(code, func(t *testing.T) {
			bindWorktree(t)
			s := getWorkerServer4064(t, 200, `{"errors":[{"message":"x","extensions":{"code":"`+code+`"}}]}`)
			out, err := runResetContext(t, s.URL, "--json")
			if err != nil {
				t.Fatal(err)
			}
			var d resetContextDTO
			if e := json.Unmarshal([]byte(out), &d); e != nil || d.Reason == nil || !strings.Contains(*d.Reason, "("+code+")") {
				t.Errorf("want the code %q in the reason, got %s (%v)", code, out, e)
			}
		})
	}
}
