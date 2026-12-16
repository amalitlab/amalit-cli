package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// cli#3749 (QA F1 on #4087): from a bound worktree these three commands write as
// the worker. Without the session the server sees the person and never warns.
func TestClaimDoorsWriteAsTheWorker3749(t *testing.T) {
	for _, fl := range flows3749(t) {
		op := map[string]string{"node set-properties": "UpdateNodeProperties", "spec supersede": "RetireSpec", "spec rescind": "RetireSpec"}[fl.name]
		if op == "" {
			continue
		}
		t.Run(fl.name, func(t *testing.T) {
			inner := fl.inner(t)
			if fl.name == "node set-properties" { // no claim: the flagless operation
				inner = nodeInner3749(t, op, "updateNodeProperties")
			}
			sessions := map[string]string{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var req struct {
					OperationName string `json:"operationName"`
				}
				_ = json.Unmarshal(body, &req)
				sessions[req.OperationName] = r.Header.Get("X-Hadron-Session")
				if req.OperationName == "GetBoundSessionEnd" { // asked of every bound write; not the fakes' subject
					_, _ = w.Write([]byte(`{"data":{"session":{"id":"s-new","endedAt":null}}}`))
					return
				}
				inner.Config.Handler.ServeHTTP(w, r)
			}))
			defer srv.Close()
			writeTeamBinding(t)
			setTeamBindingServer(t, srv.URL)
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(append(append([]string{}, fl.args...), "--server", srv.URL))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if sessions[op] != "s-new" || sessions["GetNode"] != "" {
				t.Errorf("sessions = %v, want s-new on %s and none on the reads", sessions, op)
			}
		})
	}
}
