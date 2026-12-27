//go:build !windows

package hostpoller

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// cli#4564: a host file keyed by the ref text a person wrote (a name or a URN) is rewritten, after an ACCEPTED registration, to
// the workerId the server's answer carries, and the worktrees the poller created for it move to the id in the same step. The
// ref stays as a comment. A refused or failed registration leaves both files untouched, and a file already keyed by id is not
// rewritten. Server answer used: a registered worker carries its id; a ref the server no longer resolves is refused.

// idServer answers each configured ref with its id (ids), refuses the refs in refused with the server's code, and otherwise
// answers "id-"+ref like fakeServer.
type idServer struct {
	*fakeServer
	ids     map[string]string
	refused map[string]bool
}

func (s *idServer) Register(ctx context.Context, r Registration) (RegisteredHost, error) {
	ans, err := s.fakeServer.Register(ctx, r)
	if err != nil {
		return ans, err
	}
	ans.RefusedKnown = true
	var kept []RegisteredHostWorker
	for i, w := range r.Workers {
		if s.refused[w.Worker] {
			ans.Refused = append(ans.Refused, RefusedWorker{Worker: w.Worker, Code: "HOST_WORKER_NOT_ASSIGNED"})
			continue
		}
		rw := ans.Workers[i]
		if id, ok := s.ids[w.Worker]; ok {
			rw.WorkerID = id
		} else {
			for _, id := range s.ids {
				if id == w.Worker {
					rw.WorkerID = id // a ref that is already the id resolves to itself
				}
			}
		}
		kept = append(kept, rw)
	}
	ans.Workers = kept
	return ans, nil
}

func rekeyFixture(t *testing.T, text string, srv func(*fakeServer) Server) *reloadFixture {
	t.Helper()
	fx := newReloadFixtureFrom(t, text)
	fx.p.rekeyOff = false
	if srv != nil {
		fx.p.server = srv(fx.srv)
	}
	return fx
}

func (fx *reloadFixture) fileText() string {
	fx.t.Helper()
	b, err := os.ReadFile(fx.path)
	if err != nil {
		fx.t.Fatal(err)
	}
	return string(b)
}

func workerKeys(t *testing.T, path string) []string {
	t.Helper()
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return c.WorkerRefs()
}

func TestAnAcceptedNameKeyIsRewrittenToTheWorkerIdAndItsWorktreesMove4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "01a2b0000000000000000000000000iris"}}
	})
	const id = "01a2b0000000000000000000000000iris"
	if err := fx.p.state.addCreated("iris", "acme/repo/iris-1"); err != nil {
		t.Fatal(err)
	}
	fx.step()
	if got := workerKeys(t, fx.path); !reflect.DeepEqual(got, []string{id}) {
		t.Fatalf("the file's worker keys = %v, want the id only:\n%s", got, fx.fileText())
	}
	if !strings.Contains(fx.fileText(), "was: iris") {
		t.Errorf("the ref text stays as a comment:\n%s", fx.fileText())
	}
	// The config is applied on the second poll that sees it; the worktree then belongs to the id and not to the ref.
	fx.step()
	fx.step()
	if got := fx.p.state.worktreesFor(id, nil); !reflect.DeepEqual(got, []string{"acme/repo/iris-1"}) {
		t.Fatalf("the worktree is found under the id: %v", got)
	}
	if _, stale := fx.p.state.Created["iris"]; stale {
		t.Errorf("nothing stays under the old ref once the id is in force: %v", fx.p.state.Created)
	}
	if got := fx.registered(); got != id {
		t.Fatalf("registered %q, want the id", got)
	}
}

func TestARenamedWorkerRegistersAgainFromTheRewrittenFile4564(t *testing.T) {
	const id = "01a2b0000000000000000000000000iris"
	idsrv := &idServer{ids: map[string]string{"iris": id}, refused: map[string]bool{}}
	fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server { idsrv.fakeServer = s; return idsrv })
	fx.step()
	fx.step()
	fx.step()
	// The Worker is renamed: the old name no longer resolves; its id still does.
	idsrv.refused["iris"] = true
	fx.step()
	if r := fx.kinds("worker-refused"); len(r) != 0 {
		t.Fatalf("the id still resolves after the rename: %+v", r)
	}
	if got := fx.registered(); got != id {
		t.Fatalf("registered %q, want the id", got)
	}
}

func TestARefusedOrFailedRegistrationLeavesBothFilesUntouched4564(t *testing.T) {
	for name, mk := range map[string]func(*fakeServer) Server{
		"refused": func(s *fakeServer) Server { return &idServer{fakeServer: s, refused: map[string]bool{"iris": true}} },
		"failed":  func(s *fakeServer) Server { s.registerErr = errors.New("boom"); return s },
	} {
		t.Run(name, func(t *testing.T) {
			fx := rekeyFixture(t, reloadBase, mk)
			if err := fx.p.state.addCreated("iris", "acme/repo/iris-1"); err != nil {
				t.Fatal(err)
			}
			beforeFile := fx.fileText()
			_ = fx.p.Step(context.Background())
			_ = fx.p.Step(context.Background())
			if fx.fileText() != beforeFile {
				t.Errorf("the host file changed:\n%s", fx.fileText())
			}
			// (the host id the registration records is not what is judged here: the created worktrees and the rekey note are.)
			if !reflect.DeepEqual(fx.p.state.Created, map[string][]string{"iris": {"acme/repo/iris-1"}}) || len(fx.p.state.Rekeyed) != 0 {
				t.Errorf("the state changed: created %v rekeyed %v", fx.p.state.Created, fx.p.state.Rekeyed)
			}
		})
	}
}

func TestAFileAlreadyKeyedByIdIsNotRewritten4564(t *testing.T) {
	text := strings.Replace(reloadBase, "  iris:", `  "01a2b0000000000000000000000000iris":`, 1)
	fx := rekeyFixture(t, text, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"01a2b0000000000000000000000000iris": "01a2b0000000000000000000000000iris"}}
	})
	before := fx.fileText()
	fx.step()
	fx.step()
	if fx.fileText() != before {
		t.Fatalf("an id-keyed file was rewritten:\n%s", fx.fileText())
	}
}

func TestAWriteFailureChangesNeitherTheFileNorTheState4564(t *testing.T) {
	for name, fail := range map[string]func(*testing.T, *reloadFixture){
		"the host file cannot be written": func(t *testing.T, fx *reloadFixture) {
			old := rekeyWriteFile
			rekeyWriteFile = func(string, []byte, os.FileMode) error { return errors.New("disk full") }
			t.Cleanup(func() { rekeyWriteFile = old })
		},
		"the state file cannot be written": func(t *testing.T, fx *reloadFixture) {
			blocker := fx.dir + "/blocker"
			if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			fx.p.state.path = blocker + "/state.json"
		},
	} {
		t.Run(name, func(t *testing.T) {
			fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
				return &idServer{fakeServer: s, ids: map[string]string{"iris": "01a2b0000000000000000000000000iris"}}
			})
			fx.p.state.Created["iris"] = []string{"acme/repo/iris-1"}
			fail(t, fx)
			before := fx.fileText()
			_ = fx.p.Step(context.Background())
			_ = fx.p.Step(context.Background())
			if n := len(fx.kinds("worker-rekey-skipped")); n != 1 {
				t.Fatalf("the rekey must have been attempted and said why it did not happen once, got %d events: %+v", n, fx.kinds("worker-rekey-skipped"))
			}
			if fx.fileText() != before {
				t.Errorf("the host file changed:\n%s", fx.fileText())
			}
			if !reflect.DeepEqual(fx.p.state.Created, map[string][]string{"iris": {"acme/repo/iris-1"}}) || len(fx.p.state.Rekeyed) != 0 {
				t.Errorf("the state changed: created %v rekeyed %v", fx.p.state.Created, fx.p.state.Rekeyed)
			}
		})
	}
}

func TestTwoEntriesNamingOneWorkerAreLeftAlone4564(t *testing.T) {
	text := reloadBase + "  Iris:\n    family: claude\n    launch: [claude-worker]\n"
	fx := rekeyFixture(t, text, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "same-id", "Iris": "same-id"}}
	})
	before := fx.fileText()
	fx.step()
	if fx.fileText() != before {
		t.Fatalf("two keys cannot become one id: the file must stay as written:\n%s", fx.fileText())
	}
}

func TestAQuotedUrnKeyKeepsEveryOtherByteOfTheFile4564(t *testing.T) {
	const urn = "hrn:worker:acme.com:team:iris"
	// The supervised launch is rendered first: the fixture helper reads only a key line with nothing after the colon.
	text := "# my host\n" + strings.Replace(supervisedYAML(reloadBase), "  iris:", "  '"+urn+"':  # the lead", 1)
	fx := rekeyFixture(t, text, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{urn: "01a2b0000000000000000000000000iris"}}
	})
	before := fx.fileText()
	fx.step()
	after := fx.fileText()
	if !strings.Contains(after, `"01a2b0000000000000000000000000iris":`) || strings.Contains(after, "'"+urn+"'") {
		t.Fatalf("the key is the id:\n%s", after)
	}
	if !strings.Contains(after, "the lead") || !strings.Contains(after, urn) {
		t.Errorf("the person's comment and the ref stay as comments:\n%s", after)
	}
	bl, al := strings.Split(before, "\n"), strings.Split(after, "\n")
	if len(bl) != len(al) {
		t.Fatalf("one line changed, none added or removed: %d vs %d lines", len(bl), len(al))
	}
	changed := 0
	for i := range bl {
		if bl[i] != al[i] {
			changed++
		}
	}
	if changed != 1 {
		t.Errorf("exactly the key's line differs, got %d lines", changed)
	}
}

func TestAnEditedFileIsNotOverwrittenByARekeyOfWhatWasRead4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "01a2b0000000000000000000000000iris"}}
	})
	// The operator saves an edit after the poller read the file and before its registration is answered.
	fx.p.server = &afterRegister{Server: fx.p.server, do: func() { fx.write("# edited by hand\n" + reloadBase) }}
	edited := ""
	fx.p.server.(*afterRegister).then = func() { edited = fx.fileText() }
	fx.step()
	if got := fx.fileText(); got != edited {
		t.Fatalf("the operator's edit was overwritten:\n%s", got)
	}
}

// afterRegister runs do after the server answered a registration and before the poller acts on the answer.
type afterRegister struct {
	Server
	do, then func()
}

func (a *afterRegister) Register(ctx context.Context, r Registration) (RegisteredHost, error) {
	ans, err := a.Server.Register(ctx, r)
	a.do()
	a.then()
	return ans, err
}

func TestAnIdThatIsNotPlainIsNeverWrittenIntoTheFile4564(t *testing.T) {
	// the positive control: a plain id of the same shape is rewritten.
	ctl := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "plain-id.1"}}
	})
	ctl.step()
	if !strings.Contains(ctl.fileText(), `"plain-id.1":`) {
		t.Fatalf("a plain id was not rewritten:\n%s", ctl.fileText())
	}
	for _, id := range []string{`bad"id`, "has space", "new\nline", "", strings.Repeat("a", 200), "-lead", "a: b"} {
		fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
			return &idServer{fakeServer: s, ids: map[string]string{"iris": id}}
		})
		before := fx.fileText()
		fx.step()
		if fx.fileText() != before {
			t.Errorf("id %q was written:\n%s", id, fx.fileText())
		}
	}
}

func TestARekeyedFileMustReadTheSameAsTheOneInForce4564(t *testing.T) {
	cfg := func(w map[string]WorkerConfig) *Config { return &Config{App: "a", Workers: w} }
	w := WorkerConfig{Family: "claude"}
	done := []rekeyPair{{ref: "iris", id: "id1"}}
	if err := rekeyUnchanged(cfg(map[string]WorkerConfig{"iris": w}), cfg(map[string]WorkerConfig{"id1": w}), done); err != nil {
		t.Fatalf("the plain rename reads the same: %v", err)
	}
	if rekeyUnchanged(cfg(map[string]WorkerConfig{"iris": w}), cfg(map[string]WorkerConfig{"id1": {Family: "codex"}}), done) == nil {
		t.Error("an entry that changed its content was accepted")
	}
	if rekeyUnchanged(cfg(map[string]WorkerConfig{"iris": w}), cfg(map[string]WorkerConfig{"id1": w, "extra": w}), done) == nil {
		t.Error("an added worker was accepted")
	}
	if rekeyUnchanged(cfg(map[string]WorkerConfig{"iris": w}), &Config{App: "b", Workers: map[string]WorkerConfig{"id1": w}}, done) == nil {
		t.Error("a changed setting beside the rename was accepted")
	}
}

func TestAFinishedRekeyWaitsForTheIdToBeInForce4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, nil)
	st := fx.p.state
	st.Created["iris"] = []string{"t1"}
	if _, err := st.beginRekey([]rekeyPair{{ref: "iris", id: "id1"}}); err != nil {
		t.Fatal(err)
	}
	has := func(set ...string) func(string) bool {
		return func(r string) bool {
			for _, s := range set {
				if s == r {
					return true
				}
			}
			return false
		}
	}
	// The reference is still the key in force (even with the id also configured): nothing moves, the note stays.
	for _, set := range [][]string{{"iris"}, {"iris", "id1"}} {
		if err := st.finishRekey(has(set...)); err != nil {
			t.Fatal(err)
		}
		if _, ok := st.Created["iris"]; !ok || len(st.Rekeyed) != 1 {
			t.Fatalf("with %v in force the rekey finished early: %v %v", set, st.Created, st.Rekeyed)
		}
	}
	if err := st.finishRekey(has("id1")); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Created["iris"]; ok || len(st.Rekeyed) != 0 || !reflect.DeepEqual(st.Created["id1"], []string{"t1"}) {
		t.Fatalf("the id in force finishes it: %v %v", st.Created, st.Rekeyed)
	}
}

func TestAConfigurationWithoutAFileHasNothingToRekey4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, nil)
	c := &Config{Workers: map[string]WorkerConfig{"iris": {Family: "claude"}}} // no sourcePath: built in code
	fx.p.rekeyAccepted(c, []RegisteredWorker{{Worker: "iris"}}, RegisteredHost{Workers: []RegisteredHostWorker{{WorkerID: "id1", Name: "iris"}}})
	if ev := fx.kinds("worker-rekey-skipped"); len(ev) != 0 {
		t.Fatalf("a configuration with no file tried to rewrite one: %+v", ev)
	}
}

func TestOnlyAnExactMatchOfTheAnswerIsRewrittenAndTheRestIsSaidOnce4564(t *testing.T) {
	const id = "01a2b0000000000000000000000000iris"
	const urn = "hrn:worker:acme.com:team:billie"
	// iris: written in another case than the Worker's current name; billie: by URN; "oldname": names nothing the answer carries.
	text := strings.Replace(reloadBase, "  iris:", "  Iris:", 1) + billie + strings.Replace(billie, "billie", "oldname", 1)
	text = strings.Replace(text, "  billie:", "  "+urn+":", 1)
	fx := rekeyFixture(t, text, func(s *fakeServer) Server { return &rawAnswer{fakeServer: s, urn: urn, id: id} })
	fx.step()
	fx.step()
	fx.step()
	got := workerKeys(t, fx.path)
	want := []string{"01a2b0000000000000000000000000bill", id, "oldname"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v, want %v:\n%s", got, want, fx.fileText())
	}
	ev := fx.kinds("worker-rekey-unmatched")
	if len(ev) != 1 || !strings.Contains(ev[0].Detail, "oldname") {
		t.Fatalf("the unmatched reference is said once: %+v", ev)
	}
	if n := len(fx.kinds("worker-rekey-skipped")); n != 0 {
		t.Fatalf("nothing to rewrite is not a rewrite that failed: %d skipped events", n)
	}
}

// rawAnswer accepts "Iris" as the Worker iris (name, other case) and the URN as billie, and answers nothing for any other ref.
type rawAnswer struct {
	*fakeServer
	urn, id string
}

func (s *rawAnswer) Register(ctx context.Context, r Registration) (RegisteredHost, error) {
	if _, err := s.fakeServer.Register(ctx, r); err != nil {
		return RegisteredHost{}, err
	}
	return RegisteredHost{HostID: "h1", RefusedKnown: true, Workers: []RegisteredHostWorker{
		{WorkerID: s.id, Name: "iris"},
		{WorkerID: "01a2b0000000000000000000000000bill", Name: "billie", URN: s.urn},
	}}, nil
}

func TestAKeyWithAValueOnItsLineIsNotRewritten4564(t *testing.T) {
	// An anchor on the key line is a value there: the supervised launch is rendered first, then the anchor is added.
	text := strings.Replace(supervisedYAML(reloadBase), "  iris:\n", "  iris: &w\n", 1)
	fx := rekeyFixture(t, text, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "01a2b0000000000000000000000000iris"}}
	})
	before := fx.fileText()
	fx.step()
	if fx.fileText() != before {
		t.Fatalf("the file changed:\n%s", fx.fileText())
	}
	if ev := fx.kinds("worker-rekey-skipped"); len(ev) != 1 {
		t.Fatalf("said once why: %+v", ev)
	}
}

func TestARewriteThatReadsDifferentlyIsNotWritten4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": "01a2b0000000000000000000000000iris"}}
	})
	old := rekeyText
	ran := false
	rekeyText = func(raw []byte, pairs []rekeyPair) ([]byte, []rekeyPair, map[string]string) {
		out, done, why := old(raw, pairs)
		ran = true
		changed := bytes.Replace(out, []byte("disk_tmp: /tmp/hostyaml-fixture/iris"), []byte("disk_tmp: /tmp/hostyaml-fixture/irisx"), 1)
		if bytes.Equal(changed, out) {
			t.Error("the test's own change did nothing, so it proves nothing")
		}
		return changed, done, why
	}
	t.Cleanup(func() { rekeyText = old })
	before := fx.fileText()
	fx.step()
	if !ran {
		t.Fatal("the rewrite was never attempted")
	}
	if fx.fileText() != before {
		t.Fatalf("a rewrite that changes an entry was written:\n%s", fx.fileText())
	}
	if n := len(fx.kinds("worker-rekey-skipped")); n != 1 {
		t.Fatalf("a refused rewrite is said once, got %d", n)
	}
}

// A Worker named by two different forms (its name and its URN) is one Worker: two keys cannot become one id, so neither moves.
func TestANameAndAUrnForOneWorkerAreBothLeftAlone4564(t *testing.T) {
	const urn = "hrn:worker:acme.com:team:iris"
	text := strings.Replace(reloadBase, "  iris:", "  \""+urn+"\":", 1) + strings.Replace(reloadBase[strings.Index(reloadBase, "  iris:"):strings.Index(reloadBase, "  iris:")+len("  iris:\n    family: claude\n    launch: [claude-worker]\n")], "iris", "Iris-name", 1)
	fx := rekeyFixture(t, text, func(s *fakeServer) Server { return &oneWorker{fakeServer: s, urn: urn} })
	before := fx.fileText()
	fx.step()
	if fx.fileText() != before {
		t.Fatalf("two keys for one worker were rewritten:\n%s", fx.fileText())
	}
}

type oneWorker struct {
	*fakeServer
	urn string
}

func (s *oneWorker) Register(ctx context.Context, r Registration) (RegisteredHost, error) {
	if _, err := s.fakeServer.Register(ctx, r); err != nil {
		return RegisteredHost{}, err
	}
	return RegisteredHost{HostID: "h1", RefusedKnown: true, Workers: []RegisteredHostWorker{{WorkerID: "01a2b0000000000000000000000000iris", Name: "Iris-name", URN: s.urn}}}, nil
}

// A worktree removed while the rekey is pending is gone from both keys, and is not brought back when the rekey finishes.
func TestAWorktreeRemovedDuringTheRekeyWindowStaysRemoved4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, nil)
	st := fx.p.state
	st.Created["iris"] = []string{"t1", "t2"}
	if _, err := st.beginRekey([]rekeyPair{{ref: "iris", id: "id1"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.removeCreated("t1"); err != nil {
		t.Fatal(err)
	}
	if err := st.finishRekey(func(r string) bool { return r == "id1" }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Created, map[string][]string{"id1": {"t2"}}) {
		t.Fatalf("created = %v", st.Created)
	}
}

// An overwritten note is restored when the rekey is taken back.
func TestTakingBackARekeyRestoresAnOverwrittenNote4564(t *testing.T) {
	fx := rekeyFixture(t, reloadBase, nil)
	st := fx.p.state
	if _, err := st.beginRekey([]rekeyPair{{ref: "iris", id: "id1"}}); err != nil {
		t.Fatal(err)
	}
	undo, err := st.beginRekey([]rekeyPair{{ref: "iris", id: "id2"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(st.Rekeyed, map[string]string{"iris": "id1"}) {
		t.Fatalf("rekeyed = %v", st.Rekeyed)
	}
}

// A rekey of a worker with a live agent: the reload that applies the rewritten file reads as a removed ref plus an added id; the
// agent stays, the worker still resolves, and no removed-worker entry outlives the registration that resolved it again.
func TestARekeyKeepsAWorkerWithALiveAgentConfigured4564(t *testing.T) {
	const id = "01a2b0000000000000000000000000iris"
	fx := rekeyFixture(t, reloadBase, func(s *fakeServer) Server {
		return &idServer{fakeServer: s, ids: map[string]string{"iris": id}}
	})
	fx.step()
	fx.p.mu.Lock()
	fx.p.agents = map[string]Agent{id: &fakeAgent{}}
	fx.p.mu.Unlock()
	fx.step()
	fx.step()
	if r, ok := fx.p.recipient(id); !ok || r.WorkerID != id {
		t.Fatalf("the worker no longer resolves: %+v %v", r, ok)
	}
	if _, ok := fx.p.removedWorkerFor(Operation{WorkerID: id}); ok {
		t.Fatal("a rekeyed worker is held as a removed one")
	}
	fx.p.mu.Lock()
	_, live := fx.p.agents[id]
	fx.p.mu.Unlock()
	if !live {
		t.Fatal("the live agent was dropped")
	}
	if ref, _, ok := fx.p.workerRef(Operation{WorkerID: id}); !ok || ref != id {
		t.Fatalf("workerRef = %q, %v: want the id as the configured key", ref, ok)
	}
}

func TestWriteFileAtomicKeepsTheModeAndFollowsASymlink4564(t *testing.T) {
	dir := t.TempDir()
	real := dir + "/real.yaml"
	if err := os.WriteFile(real, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	link := dir + "/link.yaml"
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(link, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced by a file: %v %v", fi, err)
	}
	b, _ := os.ReadFile(real)
	fi, _ := os.Stat(real)
	if string(b) != "new" || fi.Mode().Perm() != 0o640 {
		t.Fatalf("content %q mode %v", b, fi.Mode().Perm())
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Fatalf("a temp file was left behind: %v", ents)
	}
}
