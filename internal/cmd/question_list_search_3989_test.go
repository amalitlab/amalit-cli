package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// questionSearchServer3989 records every request's operation, document and
// variables and answers each operation from respond (status, body).
type questionSearchServer3989 struct {
	url  string
	mu   sync.Mutex
	reqs []struct {
		Op, Query string
		Vars      map[string]any
	}
}

func newQuestionSearchServer3989(t *testing.T, respond func(op string) (int, string)) *questionSearchServer3989 {
	t.Helper()
	s := &questionSearchServer3989{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/capabilities" {
			_, _ = w.Write([]byte(`{"capabilities":[]}`))
			return
		}
		var body struct {
			OperationName string         `json:"operationName"`
			Query         string         `json:"query"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.reqs = append(s.reqs, struct {
			Op, Query string
			Vars      map[string]any
		}{body.OperationName, body.Query, body.Variables})
		s.mu.Unlock()
		status, resp := respond(body.OperationName)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *questionSearchServer3989) questionRequests() (n int, last struct {
	Op, Query string
	Vars      map[string]any
}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.reqs {
		if strings.HasPrefix(r.Op, "Questions") {
			n++
			last = r
		}
	}
	return
}

const emptyQuestionPage3989 = `{"data":{"questions":{"total":7,"items":[]}}}`

func runQuestionList3989(t *testing.T, url string, args ...string) (stderr string, code int) {
	t.Helper()
	f, _ := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"question", "list"}, args...), "--server", url))
	if err := root.Execute(); err != nil {
		code = renderError(f, err)
	}
	return errOut.String(), code
}

func TestQuestionListSearchSentAsTyped3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
	errOut, code := runQuestionList3989(t, s.url, "--log", "l1", "--search", "  50% off_ ")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	n, req := s.questionRequests()
	if n != 1 || req.Vars["search"] != "  50% off_ " {
		t.Fatalf("search must be sent exactly as typed once, got %d requests, vars %v", n, req.Vars)
	}
	if !strings.Contains(errOut, "0 of 7") {
		t.Errorf("N of M must show the server total, got %q", errOut)
	}
}

func TestQuestionListWithoutSearchNamesNoSearch3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
	if errOut, code := runQuestionList3989(t, s.url, "--log", "l1"); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	n, req := s.questionRequests()
	if n != 1 {
		t.Fatalf("want one request, got %d", n)
	}
	if strings.Contains(req.Query, "search") {
		t.Errorf("the document sent without --search must not name search (an older server rejects it):\n%s", req.Query)
	}
	if _, ok := req.Vars["search"]; ok {
		t.Errorf("no search variable without the flag: %v", req.Vars)
	}
}

func TestQuestionListSearchRefusedBeforeRequest3989(t *testing.T) {
	for name, args := range map[string][]string{
		"empty":           {"--log", "l1", "--search", ""},
		"blank":           {"--log", "l1", "--search", "   \t "},
		"alone, no scope": {"--search", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
			errOut, code := runQuestionList3989(t, s.url, args...)
			if code != 2 {
				t.Fatalf("want exit 2, got %d: %s", code, errOut)
			}
			if n, _ := s.questionRequests(); n != 0 {
				t.Errorf("a usage error must send no request, sent %d", n)
			}
		})
	}
}

func TestQuestionListSearchServerBadInputExits2WithItsMessage3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) {
		return 200, `{"errors":[{"message":"search is over 200 characters","extensions":{"code":"BAD_USER_INPUT"}}],"data":null}`
	})
	errOut, code := runQuestionList3989(t, s.url, "--app", "a1", "--search", strings.Repeat("x", 201))
	if code != 2 || !strings.Contains(errOut, "search is over 200 characters") {
		t.Fatalf("want exit 2 with the server's message, got %d: %q", code, errOut)
	}
}

func TestQuestionListSearchOnOlderServerRefusesClearly3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) {
		return 400, `{"errors":[{"message":"Unknown argument \"search\" on field \"Query.questions\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	errOut, code := runQuestionList3989(t, s.url, "--log", "l1", "--search", "x")
	if code != 2 || !strings.Contains(errOut, "--search") || !strings.Contains(strings.ToLower(errOut), "server") {
		t.Fatalf("want a clear refusal naming --search and the server, got exit %d: %q", code, errOut)
	}
}

func TestQuestionListHelpDescribesSearch3989(t *testing.T) {
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"question", "list", "--help"})
	_ = root.Execute()
	help := out.String()
	for _, want := range []string{"--search", "code and title", "case", "%", "QUESTION_LOG_TOO_LARGE_FOR_FILTER"} {
		if !strings.Contains(help, want) {
			t.Errorf("help must mention %q", want)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(help), " "), "5000") {
		t.Errorf("help must say a scope over 5000 questions is refused however few match")
	}
}

// Every other filter must reach QuestionsSearch under the same variable name and
// value as it reaches Questions: the two calls take eighteen positional arguments
// with several of the same type, so a transposition would pass a test that sets
// one filter at a time (blind review of #4000).
func TestQuestionListSearchCarriesEveryOtherFilter3989(t *testing.T) {
	filters := []string{
		"--app", "app-1", "--awaiting-me", "--authorizes", "--answered", "--answered-since", "2026-11-01T00:00:00Z",
		"--asked-by-me", "--asked-by-worker", "worker-1", "--asked-by-app", "asked-app-1", "--assignee", "user-1",
		"--unassigned", "--state", "OPEN,STALE", "--tier", "SIGNED", "--priority", "HIGH,URGENT",
		"--sort", "CODE", "--limit", "5", "--offset", "10",
	}
	vars := func(args ...string) map[string]any {
		s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
		if errOut, code := runQuestionList3989(t, s.url, args...); code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		n, req := s.questionRequests()
		if n != 1 {
			t.Fatalf("want one request, got %d", n)
		}
		return req.Vars
	}
	plain := vars(filters...)
	searched := vars(append([]string{"--search", "key"}, filters...)...)
	if len(plain) != 16 {
		t.Fatalf("the fixture must set every filter: got %d variables: %v", len(plain), plain)
	}
	if searched["search"] != "key" {
		t.Fatalf("search missing: %v", searched)
	}
	delete(searched, "search")
	pj, _ := json.Marshal(plain)
	sj, _ := json.Marshal(searched)
	if string(pj) != string(sj) {
		t.Errorf("filters differ between Questions and QuestionsSearch:\nplain    %s\nsearched %s", pj, sj)
	}
}

func TestQuestionListSearchJSONKeepsShapeAndServerTotal3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"question", "list", "--log", "l1", "--search", "x", "--json", "--server", s.url})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatal(err)
	}
	// cli#4727 added assignedToOthers (0 here: the empty page names none); nothing else joined the page.
	if len(got) != 3 || string(got["total"]) != "7" || string(got["items"]) != "[]" || string(got["assignedToOthers"]) != "0" {
		t.Errorf("want exactly total 7, assignedToOthers 0 and items [], got %s", out.String())
	}
}
