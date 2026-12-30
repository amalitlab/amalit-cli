package team

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
)

// fakeModelSweep records the order of the calls of one pass.
type fakeModelSweep struct {
	calls     []string
	lookups   int // transcript-path lookups (a server round trip each)
	sessions  []modelSweepSession
	files     map[string]string // recorded path by session
	models    map[string]string // model by recorded path
	readErr   error
	reports   []gqltypes.ReportHostSessionModelInput
	answer    func(in gqltypes.ReportHostSessionModelInput) (bool, error)
	afterRead func()
	logs      []string
	store     *reportedModels
	clock     time.Time
}

func (f *fakeModelSweep) deps() modelSweepDeps {
	if f.store == nil {
		f.store = loadReportedModels("")
	}
	return modelSweepDeps{
		app: "hrn:app:acme.com:team",
		versions: func(context.Context) ([]modelSweepSession, error) {
			f.calls = append(f.calls, "versions")
			return f.sessions, nil
		},
		transcript: func(_ context.Context, id string) (string, error) {
			f.lookups++
			return f.files[id], nil
		},
		read: func(rec string, _ []string) (string, error) {
			f.calls = append(f.calls, "read")
			if f.afterRead != nil {
				f.afterRead()
			}
			return f.models[rec], f.readErr
		},
		report: func(_ context.Context, in gqltypes.ReportHostSessionModelInput) (bool, error) {
			f.calls = append(f.calls, "report")
			f.reports = append(f.reports, in)
			if f.answer != nil {
				return f.answer(in)
			}
			return true, nil
		},
		now:   func() time.Time { return f.clock },
		store: f.store,
		log:   func(format string, _ ...any) { f.logs = append(f.logs, format) },
	}
}

func oneSession(version string) *fakeModelSweep {
	return &fakeModelSweep{
		sessions: []modelSweepSession{{SessionID: "s1", Version: version}},
		files:    map[string]string{"s1": "/t/s1.jsonl"},
		models:   map[string]string{"/t/s1.jsonl": "claude-opus-5-5"},
		clock:    time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
	}
}

// Condition 2: the version is taken from the desired state BEFORE the session file is read. The host reads Opus, the
// session then reports Sonnet (the version moves), and the host sends Opus with the OLD version: the server discards it.
// A version taken just before sending would carry the new one and overwrite Sonnet.
func TestModelSweepTakesTheVersionBeforeReadingTheFile4634(t *testing.T) {
	f := oneSession("v1")
	f.afterRead = func() {
		// The session reports a newer model during our read: the server's version moves on. A sweep that asked again
		// before sending would see "v2".
		f.sessions = []modelSweepSession{{SessionID: "s1", Version: "v2"}}
	}
	f.answer = func(in gqltypes.ReportHostSessionModelInput) (bool, error) {
		return in.ObservedVersion != nil && *in.ObservedVersion == "v2", nil // only a fresh version is applied
	}
	runModelSweep(context.Background(), f.deps())
	if !slices.Equal(f.calls, []string{"versions", "read", "report"}) {
		t.Fatalf("order %v, want versions, read, report (one desired-state read, before the file)", f.calls)
	}
	if len(f.reports) != 1 || f.reports[0].ObservedVersion == nil || *f.reports[0].ObservedVersion != "v1" {
		t.Fatalf("sent %+v, want observedVersion v1 (the one held before the read)", f.reports)
	}
	if f.store.get("s1") != "" {
		t.Error("applied:false must not mark the session reported")
	}
}

// Condition 3: applied:false is not "reported": the next pass re-reads with the fresh version; applied:true marks it, and
// an unchanged session then costs no call, while a change is reported again.
func TestModelSweepReportsOnlyAChangeAndNeverMarksADiscard4634(t *testing.T) {
	f := oneSession("v1")
	applied := false
	f.answer = func(gqltypes.ReportHostSessionModelInput) (bool, error) { return applied, nil }
	runModelSweep(context.Background(), f.deps())
	f.sessions = []modelSweepSession{{SessionID: "s1", Version: "v2"}}
	applied = true
	runModelSweep(context.Background(), f.deps())
	if len(f.reports) != 2 || *f.reports[1].ObservedVersion != "v2" {
		t.Fatalf("reports %+v, want a second one with the fresh version v2", f.reports)
	}
	runModelSweep(context.Background(), f.deps()) // unchanged
	if len(f.reports) != 2 {
		t.Fatalf("an unchanged session was reported again: %d reports", len(f.reports))
	}
	f.models["/t/s1.jsonl"] = "claude-sonnet-5-5"
	runModelSweep(context.Background(), f.deps())
	if len(f.reports) != 3 || f.reports[2].LlmModel != "claude-sonnet-5-5" {
		t.Fatalf("a change must be reported: %+v", f.reports)
	}
}

// Condition 1: a file that cannot be read, or names no model, sends nothing.
func TestModelSweepSendsNothingWithoutAModel4634(t *testing.T) {
	f := oneSession("v1")
	f.readErr = errors.New("model unavailable")
	runModelSweep(context.Background(), f.deps())
	g := oneSession("v1")
	g.models["/t/s1.jsonl"] = "  "
	runModelSweep(context.Background(), g.deps())
	h := oneSession("v1")
	h.files["s1"] = ""
	runModelSweep(context.Background(), h.deps())
	if len(f.reports)+len(g.reports)+len(h.reports) != 0 {
		t.Fatal("no model, no report")
	}
}

// Condition 6: observedAt is the time the file was read; an empty version is omitted from the wire, never null.
func TestModelSweepInputShape4634(t *testing.T) {
	f := oneSession("")
	runModelSweep(context.Background(), f.deps())
	if len(f.reports) != 1 {
		t.Fatalf("reports %+v", f.reports)
	}
	if f.reports[0].ObservedAt != "2026-12-29T12:00:00Z" || f.reports[0].SessionId != "s1" || f.reports[0].AppRef != "hrn:app:acme.com:team" {
		t.Errorf("input %+v", f.reports[0])
	}
	raw, _ := json.Marshal(f.reports[0])
	if strings.Contains(string(raw), "observedVersion") || strings.Contains(string(raw), "family") {
		t.Errorf("unset observedVersion and family must be omitted, got %s", raw)
	}
}

// Condition 4: SESSION_NOT_FOUND stops reports for that session, never the pass; another error is logged and the pass
// goes on.
func TestModelSweepNeverFailsOnARefusal4634(t *testing.T) {
	f := oneSession("v1")
	f.sessions = append(f.sessions, modelSweepSession{SessionID: "s2", Version: "w1"}, modelSweepSession{SessionID: "s3"})
	f.files["s2"], f.files["s3"] = "/t/s2.jsonl", "/t/s3.jsonl"
	f.models["/t/s2.jsonl"], f.models["/t/s3.jsonl"] = "claude-opus-5-5", "claude-opus-5-5"
	f.answer = func(in gqltypes.ReportHostSessionModelInput) (bool, error) {
		switch in.SessionId {
		case "s1":
			return false, gqlerror.List{{Message: "x", Extensions: map[string]any{"code": "SESSION_NOT_FOUND"}}}
		case "s2":
			return false, errors.New("connection reset")
		}
		return true, nil
	}
	runModelSweep(context.Background(), f.deps())
	if len(f.reports) != 3 {
		t.Fatalf("the pass must reach every session, got %d reports", len(f.reports))
	}
	if f.store.get("s1") != "" || f.store.get("s2") != "" || f.store.get("s3") == "" {
		t.Errorf("only the applied session is marked: %v", f.store.byID)
	}
}

// Condition 5: an older server, decided from the parsed unknown-field rejection and nothing in a message string. The
// stub is a server that predates amalit-server#9363: it answers 400 with the validation envelope for each document.
func TestModelSweepAgainstAnOlderServer4634(t *testing.T) {
	stub := func(field, typeName string) graphql.Client {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Cannot query field \"` + field + `\" on type \"` + typeName + `\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`))
		}))
		t.Cleanup(srv.Close)
		c, err := api.NewClient(srv.URL, "key", srv.Client())
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	_, err := gen.HostSessionModelVersions(context.Background(), stub("modelReportVersion", "WorkerDesiredState"), "app", "host")
	if !api.IsUnknownTypeField(err, "WorkerDesiredState", "modelReportVersion") {
		t.Fatalf("an older server's desired-state refusal must be recognised: %v", err)
	}
	if _, err = gen.ReportHostSessionModel(context.Background(), stub("reportHostSessionModel", "Mutation"), &gqltypes.ReportHostSessionModelInput{}); !api.IsUnknownTypeField(err, "Mutation", "reportHostSessionModel") {
		t.Fatalf("an older server's mutation refusal must be recognised: %v", err)
	}
	// Not by prose: a message that merely mentions the field, or a different type, is not it.
	for _, e := range []error{
		gqlerror.List{{Message: `the sweep says Cannot query field "modelReportVersion" on type "WorkerDesiredState".`}},
		gqlerror.List{{Message: `Cannot query field "modelReportVersion" on type "Worker".`}},
		errors.New(`Cannot query field "modelReportVersion" on type "WorkerDesiredState".`),
	} {
		if api.IsUnknownTypeField(e, "WorkerDesiredState", "modelReportVersion") {
			t.Errorf("%v must not read as an older server", e)
		}
	}

	// The pass: an older server's desired state ends it quietly with no read and no report.
	f := oneSession("v1")
	d := f.deps()
	d.versions = func(context.Context) ([]modelSweepSession, error) {
		return nil, gqlerror.List{{Message: `Cannot query field "modelReportVersion" on type "WorkerDesiredState".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
	}
	runModelSweep(context.Background(), d)
	if len(f.calls) != 0 || len(f.logs) != 0 {
		t.Errorf("an older server is skipped without a read, a report or noise: %v %v", f.calls, f.logs)
	}
	// An older server that has the field but not the door stops the pass at the first report.
	g := oneSession("v1")
	g.sessions = append(g.sessions, modelSweepSession{SessionID: "s2"})
	g.files["s2"], g.models["/t/s2.jsonl"] = "/t/s2.jsonl", "claude-opus-5-5"
	g.answer = func(gqltypes.ReportHostSessionModelInput) (bool, error) {
		return false, gqlerror.List{{Message: `Cannot query field "reportHostSessionModel" on type "Mutation".`, Extensions: map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}}}
	}
	runModelSweep(context.Background(), g.deps())
	if len(g.reports) != 1 {
		t.Errorf("the pass must stop at the first refusal by an older server, got %d reports", len(g.reports))
	}
	// The real older server (graphql-js validate, cli#4664) also answers an unknown-type error for the input type of the
	// mutation's variable: that shape stops the pass too, with no "model report failed" line per session.
	h := oneSession("v1")
	h.sessions = append(h.sessions, modelSweepSession{SessionID: "s2"})
	h.files["s2"], h.models["/t/s2.jsonl"] = "/t/s2.jsonl", "claude-opus-5-5"
	ext := map[string]any{"code": "GRAPHQL_VALIDATION_FAILED"}
	h.answer = func(gqltypes.ReportHostSessionModelInput) (bool, error) {
		return false, gqlerror.List{
			{Message: `Unknown type "ReportHostSessionModelInput".`, Extensions: ext},
			{Message: `Cannot query field "reportHostSessionModel" on type "Mutation".`, Extensions: ext},
		}
	}
	runModelSweep(context.Background(), h.deps())
	if len(h.reports) != 1 || len(h.logs) != 0 {
		t.Errorf("a real older server's two errors must stop the pass quietly, got %d reports, logs %v", len(h.reports), h.logs)
	}
}

// What was confirmed survives to the next pass (the sweep is a one-shot process), and sessions that closed are dropped.
func TestReportedModelsPersist4634(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-models.json")
	f := oneSession("v1")
	f.store = loadReportedModels(path)
	runModelSweep(context.Background(), f.deps())
	g := oneSession("v1")
	g.store = loadReportedModels(path)
	runModelSweep(context.Background(), g.deps())
	if len(g.reports) != 0 {
		t.Fatalf("a confirmed model was reported again after a restart: %+v", g.reports)
	}
	g.sessions = nil
	runModelSweep(context.Background(), g.deps())
	if again := loadReportedModels(path); again.get("s1") != "" {
		t.Error("a closed session must be forgotten")
	}
}

// BLIND F1 on #4644: a pass in which nothing changed costs no server call per open session. The recorded transcript
// path is asked for once, then remembered across passes (the sweep is one-shot). Red against a lookup on every pass.
func TestModelSweepAnUnchangedPassAsksTheServerForNoTranscriptPath4634(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-models.json")
	f := oneSession("v1")
	f.store = loadReportedModels(path)
	runModelSweep(context.Background(), f.deps())
	if f.lookups != 1 {
		t.Fatalf("the first pass looks the path up once: %d", f.lookups)
	}
	g := oneSession("v1")
	g.store = loadReportedModels(path)
	runModelSweep(context.Background(), g.deps())
	runModelSweep(context.Background(), g.deps())
	if g.lookups != 0 || len(g.reports) != 0 {
		t.Errorf("an unchanged session needs no lookup and no report: lookups=%d reports=%d", g.lookups, len(g.reports))
	}
}
