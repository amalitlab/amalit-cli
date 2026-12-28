package team

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// S3: replacing ANOTHER worker's binding keeps that session's record (its process still names it, and the record is what makes
// the selector refuse); replacing the same worker's own session (a reset) drops the old one.
func TestReplacedBindingKeepsAnotherWorkersRecord4537(t *testing.T) {
	st := &sessioncred.Store{Dir: t.TempDir()}
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, SessionStoreFn: func() (*sessioncred.Store, error) { return st, nil }}
	const server = "https://h.invalid"
	save := func(id, worker string) {
		if err := st.Save(sessioncred.Record{SessionID: id, WorkerID: worker, AppID: "a", Server: server, Accepted: true, Credential: sessioncred.NewSecret("hdr_wsc_" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(id string) bool {
		_, found, err := st.Load(server, id)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	save("sA", "wA")
	dropReplacedCredential(f, server, &binding{SessionID: "sA", WorkerID: "wA"}, "sB", "wB")
	if !has("sA") {
		t.Error("another worker's record must stay when its binding is replaced")
	}
	dropReplacedCredential(f, server, &binding{SessionID: "sA", WorkerID: "wA"}, "sA2", "wA")
	if has("sA") {
		t.Error("the same worker's replaced session record must be dropped")
	}
	save("sC", "wC")
	dropReplacedCredential(f, server, &binding{SessionID: "sC", WorkerID: "wC"}, "sC", "wC")
	if !has("sC") {
		t.Error("the session being kept must not be dropped")
	}
}

// Empty and nil cases of the replace rule: nothing to drop, and an older binding with no worker recorded is kept (the safe
// direction: a stale record, never a credential sent for the wrong worker).
func TestDropReplacedCredentialEdges4537(t *testing.T) {
	st := &sessioncred.Store{Dir: t.TempDir()}
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io, SessionStoreFn: func() (*sessioncred.Store, error) { return st, nil }}
	const server = "https://h.invalid"
	if err := st.Save(sessioncred.Record{SessionID: "sA", WorkerID: "wA", AppID: "a", Server: server, Accepted: true, Credential: sessioncred.NewSecret("hdr_wsc_A")}); err != nil {
		t.Fatal(err)
	}
	dropReplacedCredential(f, server, nil, "sB", "wB")
	dropReplacedCredential(f, server, &binding{}, "sB", "wB")
	dropReplacedCredential(f, server, &binding{SessionID: "sA"}, "sA2", "wA") // no worker recorded in the old binding
	if _, found, _ := st.Load(server, "sA"); !found {
		t.Error("none of the nil, empty or worker-less cases may drop a record")
	}
}
