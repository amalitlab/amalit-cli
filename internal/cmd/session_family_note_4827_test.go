package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// cli#4827 (amalit-server#10032): `session start` and `session set-model` print the server's familyNote, when it has one, as a
// warning on stderr in the human output only. --json carries it as a field and prints nothing extra; the exit code and the
// success of the command never change because of it; a server without the field works unchanged.

const familyNote4827 = "family \"gibberish\" is not one the matcher knows (known: claude, codex, glm, kimi)"

// withNote4827 puts a familyNote (a JSON literal) on the started-session answer.
func withNote4827(note string) string {
	session := startedSessionJSON
	out := strings.Replace(session, `"llmModel":`, `"familyNote":`+note+`,"llmModel":`, 1)
	if out == session {
		panic("withNote4827 matched nothing: the session fixture changed")
	}
	return out
}

func startWith4827(t *testing.T, session string, args ...string) run4537 {
	t.Helper()
	isolate4537(t)
	t.Setenv("AMALIT_TOKEN", person4537)
	teamGitDir(t)
	gql, _ := captureGraphQL(t, bindFixtures4537(map[string]string{"StartTeamSession": `{"data":{"startSession":` + session + `}}`}))
	return exec4537(t, gql.URL, append([]string{"team", "session", "start", "--as", "Iris", "--tool", "claude-code", "--family", "gibberish", "-m", "acme.com::eng-team"}, args...)...)
}

func TestStartPrintsTheFamilyNoteOnStderr4827(t *testing.T) {
	r := startWith4827(t, withNote4827(strconvQuote4827(familyNote4827)))
	if r.err != nil || r.code != 0 {
		t.Fatalf("a note never fails the start: %v (exit %d)\n%s", r.err, r.code, r.errOut)
	}
	if !strings.Contains(r.errOut, familyNote4827) || !strings.Contains(r.errOut, "warning") {
		t.Errorf("the note is a warning on stderr:\n%s", r.errOut)
	}
	if strings.Contains(r.out, "gibberish") && strings.Contains(r.out, "matcher knows") {
		t.Errorf("the note reached stdout:\n%s", r.out)
	}
}

func TestStartJSONCarriesTheFamilyNoteAndPrintsNothingExtra4827(t *testing.T) {
	r := startWith4827(t, withNote4827(strconvQuote4827(familyNote4827)), "--json")
	if r.err != nil {
		t.Fatalf("start: %v\n%s", r.err, r.errOut)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(r.out), &doc); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, r.out)
	}
	if doc["familyNote"] != familyNote4827 {
		t.Errorf("familyNote = %v", doc["familyNote"])
	}
	if strings.Contains(r.errOut, "matcher knows") {
		t.Errorf("--json prints nothing extra, and the note is a field:\n%s", r.errOut)
	}
}

func TestStartWithoutANoteSaysNothingAndJSONIsNull4827(t *testing.T) {
	for name, session := range map[string]string{
		"field absent (an older answer)": startedSessionJSON,
		"null":                           withNote4827("null"),
	} {
		t.Run(name, func(t *testing.T) {
			r := startWith4827(t, session)
			if r.err != nil || strings.Contains(r.errOut, "warning: family") || strings.Contains(r.errOut, "matcher knows") {
				t.Errorf("no note, no warning: %v\n%s", r.err, r.errOut)
			}
			j := startWith4827(t, session, "--json")
			var doc map[string]any
			if err := json.Unmarshal([]byte(j.out), &doc); err != nil {
				t.Fatalf("%v\n%s", err, j.out)
			}
			if v, present := doc["familyNote"]; !present || v != nil {
				t.Errorf("--json carries familyNote: null, got %v (present %v)", v, present)
			}
		})
	}
}

// The note comes from a server: it is text, never terminal control.
func TestTheFamilyNoteIsPrintedWithControlCharactersStripped4827(t *testing.T) {
	hostile := "bad \x1b[31mred\x1b[0m \r\nforged: line \u202eevil\x07"
	r := startWith4827(t, withNote4827(strconvQuote4827(hostile)))
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, bad := range []string{"\x1b", "\r", "\x07", "\u202e"} {
		if strings.Contains(r.errOut, bad) {
			t.Errorf("stderr carries %q:\n%q", bad, r.errOut)
		}
	}
	if !strings.Contains(r.errOut, "red") || !strings.Contains(r.errOut, "forged: line") {
		t.Errorf("the text itself is kept:\n%q", r.errOut)
	}
	for _, l := range strings.Split(strings.TrimRight(r.errOut, "\n"), "\n") {
		if strings.HasPrefix(l, "forged") {
			t.Errorf("a note must stay one line; it forged a line of its own:\n%q", r.errOut)
		}
	}
}

func setModelNote4827(t *testing.T, note string, args ...string) (string, string, error) {
	t.Helper()
	setupSync(t, "")
	body := modelLogSessionJSON
	if note != "" {
		body = strings.Replace(body, `"llmModel":"initial-model"`, `"familyNote":`+note+`,"llmModel":"initial-model"`, 1)
	}
	gql, _ := captureGraphQL(t, map[string]string{"UpdateTeamSession": body})
	return runSyncOut(t, "", gql.URL, append([]string{"set-model"}, args...)...)
}

func TestSetModelPrintsTheFamilyNoteOnStderr4827(t *testing.T) {
	out, errOut, err := setModelNote4827(t, strconvQuote4827(familyNote4827), "--family", "gibberish")
	if err != nil {
		t.Fatalf("a note never fails set-model: %v", err)
	}
	if !strings.Contains(errOut, familyNote4827) || !strings.Contains(errOut, "warning") || strings.Contains(out, "matcher knows") {
		t.Errorf("a warning on stderr, nothing on stdout:\nout=%q\nerr=%q", out, errOut)
	}
	if !strings.Contains(out, "reported") {
		t.Errorf("the report itself is unchanged: %q", out)
	}
}

func TestSetModelJSONCarriesTheFamilyNote4827(t *testing.T) {
	out, errOut, err := setModelNote4827(t, strconvQuote4827(familyNote4827), "--family", "gibberish", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if e := json.Unmarshal([]byte(out), &doc); e != nil {
		t.Fatalf("%v\n%s", e, out)
	}
	if doc["familyNote"] != familyNote4827 || doc["reported"] != true {
		t.Errorf("doc = %v", doc)
	}
	if strings.Contains(errOut, "matcher knows") {
		t.Errorf("--json prints nothing extra: %q", errOut)
	}
}

func TestSetModelWithoutANoteSaysNothing4827(t *testing.T) {
	for _, note := range []string{"", "null"} {
		out, errOut, err := setModelNote4827(t, note, "--family", "codex")
		if err != nil || strings.Contains(errOut, "warning") || !strings.Contains(out, "reported") {
			t.Errorf("note %q: err=%v\nout=%q\nerr=%q", note, err, out, errOut)
		}
	}
}

// A server older than the field refuses the whole document at validation, before anything runs: the same request goes once
// more without the field, and the command succeeds with no note. Any other refusal is not retried.
func TestAnOlderServerWithoutFamilyNoteWorksUnchanged4827(t *testing.T) {
	reject := `{"errors":[{"message":"Cannot query field \"familyNote\" on type \"Session\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`
	for _, op := range []string{"StartTeamSession", "UpdateTeamSession"} {
		t.Run(op, func(t *testing.T) {
			var mu sync.Mutex
			var queries []string
			setup := func() (url string) {
				var inner string
				if op == "StartTeamSession" {
					isolate4537(t)
					t.Setenv("AMALIT_TOKEN", person4537)
					teamGitDir(t)
					g, _ := captureGraphQL(t, bindFixtures4537(map[string]string{"StartTeamSession": `{"data":{"startSession":` + startedSessionJSON + `}}`}))
					inner = g.URL
				} else {
					setupSync(t, "")
					g, _ := captureGraphQL(t, map[string]string{"UpdateTeamSession": modelLogSessionJSON})
					inner = g.URL
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					var q struct {
						OperationName string `json:"operationName"`
						Query         string `json:"query"`
					}
					_ = json.Unmarshal(body, &q)
					if q.OperationName == op {
						mu.Lock()
						queries = append(queries, q.Query)
						mu.Unlock()
						if strings.Contains(q.Query, "familyNote") {
							w.Header().Set("Content-Type", "application/json")
							_, _ = w.Write([]byte(reject))
							return
						}
					}
					req, _ := http.NewRequest(r.Method, inner+r.URL.Path, bytes.NewReader(body))
					req.Header = r.Header.Clone()
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						http.Error(w, err.Error(), http.StatusBadGateway)
						return
					}
					defer resp.Body.Close()
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.Copy(w, resp.Body)
				}))
				t.Cleanup(srv.Close)
				return srv.URL
			}
			url := setup()
			var err error
			var errOut string
			if op == "StartTeamSession" {
				r := exec4537(t, url, "team", "session", "start", "--as", "Iris", "--tool", "claude-code", "--family", "codex", "-m", "acme.com::eng-team")
				err, errOut = r.err, r.errOut
			} else {
				_, errOut, err = runSyncOut(t, "", url, "set-model", "--family", "codex")
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil || len(queries) != 2 || strings.Contains(queries[1], "familyNote") || !strings.Contains(queries[0], "familyNote") {
				t.Fatalf("want one retry without the field: err=%v requests=%d\n%s", err, len(queries), errOut)
			}
			if strings.Contains(errOut, "warning") {
				t.Errorf("an older server says nothing about the family:\n%s", errOut)
			}
		})
	}
}

func strconvQuote4827(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Only the validation refusal of the field is retried: any other refusal of the write reaches the caller once, as it came.
func TestAnotherRefusalOfSetModelIsNotRetried4827(t *testing.T) {
	setupSync(t, "")
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "UpdateTeamSession") {
			mu.Lock()
			n++
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errors":[{"message":"session is not yours","extensions":{"code":"FORBIDDEN"}}],"data":null}`))
	}))
	t.Cleanup(srv.Close)
	_, _, err := runSyncOut(t, "", srv.URL, "set-model", "--family", "codex")
	mu.Lock()
	defer mu.Unlock()
	if err == nil || n != 1 {
		t.Errorf("want the refusal once, not retried: err=%v requests=%d", err, n)
	}
}
