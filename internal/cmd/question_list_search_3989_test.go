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

func runQuestionList3989(t *testing.T, url string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	f, out := testFactory(t)
	var errOut strings.Builder
	f.IOStreams.ErrOut = &errOut
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"question", "list"}, args...), "--server", url))
	if err := root.Execute(); err != nil {
		code = renderError(f, err)
	}
	return out.String(), errOut.String(), code
}

func TestQuestionListSearchSentAsTyped3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) { return 200, emptyQuestionPage3989 })
	_, errOut, code := runQuestionList3989(t, s.url, "--log", "l1", "--search", "  50% off_ ")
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
	if _, errOut, code := runQuestionList3989(t, s.url, "--log", "l1"); code != 0 {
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
			_, errOut, code := runQuestionList3989(t, s.url, args...)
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
	_, errOut, code := runQuestionList3989(t, s.url, "--app", "a1", "--search", strings.Repeat("x", 201))
	if code != 2 || !strings.Contains(errOut, "search is over 200 characters") {
		t.Fatalf("want exit 2 with the server's message, got %d: %q", code, errOut)
	}
}

func TestQuestionListSearchOnOlderServerRefusesClearly3989(t *testing.T) {
	s := newQuestionSearchServer3989(t, func(string) (int, string) {
		return 400, `{"errors":[{"message":"Unknown argument \"search\" on field \"Query.questions\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	_, errOut, code := runQuestionList3989(t, s.url, "--log", "l1", "--search", "x")
	if code == 0 || !strings.Contains(errOut, "--search") || !strings.Contains(strings.ToLower(errOut), "server") {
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
