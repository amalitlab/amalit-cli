package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/modelreport"
)

// The host sweep reports the model each of its worker sessions runs (cli#4634, companion of amalit-server#9336,
// cor:agt:070:04 and cor:agt:060:04). It runs after the reconcile and can never fail it: a refusal, a network error, an
// unreadable file or an older server only mean nothing is reported this pass.

// modelSweepSession is one open session of this host's desired state.
type modelSweepSession struct {
	SessionID string
	// Version is WorkerDesiredState.modelReportVersion as it was when the desired state was read; "" is null.
	Version   string
	Worktrees []string
}

// modelSweepDeps are the seams of one pass; the real ones are built by newModelSweepDeps.
type modelSweepDeps struct {
	// versions reads the desired state. It is called ONCE, BEFORE any session file is read: the version a report
	// carries is the one held before the read (a pinned test), so a report raced by a newer one is discarded.
	versions func(ctx context.Context) ([]modelSweepSession, error)
	// transcript is the transcript path the server recorded for the session ("" when none).
	transcript func(ctx context.Context, sessionID string) (string, error)
	// read is modelreport's reader of a recorded transcript.
	read   func(recorded string, cwds []string) (string, error)
	report func(ctx context.Context, in gqltypes.ReportHostSessionModelInput) (applied bool, err error)
	now    func() time.Time
	app    string
	store  *reportedModels
	log    func(format string, args ...any)
}

// runModelSweep makes one pass. It returns nothing: it never fails the sweep.
func runModelSweep(ctx context.Context, d modelSweepDeps) {
	sessions, err := d.versions(ctx)
	if err != nil {
		// A server older than amalit-server#9363 has no WorkerDesiredState.modelReportVersion: skip, no noise.
		if !api.IsUnknownTypeField(err, "WorkerDesiredState", "modelReportVersion") {
			d.log("model report skipped: desired state unreadable")
		}
		return
	}
	open := map[string]bool{}
	for _, s := range sessions {
		open[s.SessionID] = true
	}
	d.store.retain(open)
	defer d.store.save() // also on the older-server return below
	for _, s := range sessions {
		// The recorded path does not change within a session, so it is asked for once and remembered: a pass in which
		// nothing changed costs a file read per open session and no server call but the desired state. A failed read
		// forgets it (below).
		recorded := d.store.path(s.SessionID)
		if recorded == "" {
			var err error
			recorded, err = d.transcript(ctx, s.SessionID)
			if err != nil || recorded == "" {
				continue
			}
			d.store.setPath(s.SessionID, recorded)
		}
		model, err := d.read(recorded, s.Worktrees)
		// The reading's time: right after the file was read. A file that cannot be read, or names no model, sends
		// nothing: a report never clears a known model.
		observed := d.now()
		if err != nil {
			// The file the path names may have moved or been deleted while the session is open: forget the path, so the
			// next pass asks the server for it again (cli#4645) instead of reading a dead one until the session ends.
			// Only a failed read drops it, and the lookup happens on the next pass, so a read that keeps failing costs
			// the server one question per pass, never a loop inside one.
			d.store.dropPath(s.SessionID)
			continue
		}
		if strings.TrimSpace(model) == "" {
			continue
		}
		if d.store.get(s.SessionID) == model {
			continue // report only a change or a first observation
		}
		in := gqltypes.ReportHostSessionModelInput{
			AppRef: d.app, SessionId: s.SessionID, LlmModel: model,
			ObservedAt: observed.UTC().Format(time.RFC3339Nano),
		}
		if s.Version != "" {
			v := s.Version
			in.ObservedVersion = &v
		}
		applied, err := d.report(ctx, in)
		switch {
		case err == nil && applied:
			d.store.set(s.SessionID, model)
		case err == nil:
			// applied:false is normal (the version moved, or a newer report stands): not marked reported, so the
			// next pass re-reads with the fresh version.
		case api.IsUnknownTypeFieldWithInputs(err, "Mutation", "reportHostSessionModel", "ReportHostSessionModelInput"): // the real older-server shape also names the input type (cli#4664)
			return // an older server without the door
		case api.ServerCodeOf(err) == "SESSION_NOT_FOUND":
			// Stops for this session until the next desired state, which is the next pass.
			d.log("model report refused: session not found for this host")
		default:
			d.log("model report failed: not sent or not confirmed")
		}
	}
}

// reportedModels remembers, per session, the model the server confirmed (applied: true) and the transcript path it
// recorded, so an unchanged session costs no report and no path lookup. The sweep is a one-shot process, so it lives in
// a file beside the host state.
type reportedModels struct {
	file  string
	byID  map[string]string
	paths map[string]string
	dirty bool
}

type reportedModelsFile struct {
	Models map[string]string `json:"models"`
	Paths  map[string]string `json:"paths"`
}

func loadReportedModels(path string) *reportedModels {
	r := &reportedModels{file: path, byID: map[string]string{}, paths: map[string]string{}}
	if raw, err := os.ReadFile(path); err == nil {
		var f reportedModelsFile
		if json.Unmarshal(raw, &f) == nil {
			if f.Models != nil {
				r.byID = f.Models
			}
			if f.Paths != nil {
				r.paths = f.Paths
			}
		}
	}
	return r
}

func (r *reportedModels) path(id string) string { return r.paths[id] }

func (r *reportedModels) setPath(id, p string) {
	r.paths[id] = p
	r.dirty = true
}

// dropPath forgets a session's recorded transcript path, so the next pass looks it up again.
func (r *reportedModels) dropPath(id string) {
	if _, ok := r.paths[id]; ok {
		delete(r.paths, id)
		r.dirty = true
	}
}

func (r *reportedModels) get(id string) string { return r.byID[id] }

func (r *reportedModels) set(id, model string) {
	r.byID[id] = model
	r.dirty = true
}

// retain drops sessions that are no longer open, so the file does not grow.
func (r *reportedModels) retain(open map[string]bool) {
	for id := range r.byID {
		if !open[id] {
			delete(r.byID, id)
			r.dirty = true
		}
	}
	for id := range r.paths {
		if !open[id] {
			delete(r.paths, id)
			r.dirty = true
		}
	}
}

func (r *reportedModels) save() {
	if !r.dirty || r.file == "" {
		return
	}
	raw, err := json.Marshal(reportedModelsFile{Models: r.byID, Paths: r.paths})
	if err != nil {
		return
	}
	tmp := r.file + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil && os.Rename(tmp, r.file) == nil {
		r.dirty = false
	}
}

// sweepModelReport is the real pass, after the reconcile of `team host sweep`. The version read and the report go with
// the HOST key (host:operate), the recorded transcript path with the sweep's own credential, none with a session.
func sweepModelReport(ctx context.Context, f *cmdutil.Factory, cfg *hostpoller.Config, configPath, host string, errOut io.Writer) {
	ctx = api.WithoutSession(ctx)
	_, _, srv, err := loadHostPoller(ctx, f, configPath)
	if err != nil {
		return
	}
	manager, err := f.GraphQLClient()
	if err != nil {
		return
	}
	runModelSweep(ctx, modelSweepDeps{
		app: cfg.App,
		versions: func(ctx context.Context) ([]modelSweepSession, error) {
			resp, err := gen.HostSessionModelVersions(ctx, srv.client, cfg.App, host)
			if err != nil {
				return nil, err
			}
			out := []modelSweepSession{}
			if resp.HostDesiredState == nil {
				return out, nil
			}
			for _, w := range resp.HostDesiredState.Workers {
				if w == nil || w.OpenSessionId == nil || *w.OpenSessionId == "" {
					continue
				}
				s := modelSweepSession{SessionID: *w.OpenSessionId}
				if w.ModelReportVersion != nil {
					s.Version = *w.ModelReportVersion
				}
				for _, t := range w.Worktrees {
					s.Worktrees = append(s.Worktrees, t)
					if !filepath.IsAbs(t) && cfg.WorktreesRoot != "" {
						s.Worktrees = append(s.Worktrees, filepath.Join(cfg.WorktreesRoot, t))
					}
				}
				out = append(out, s)
			}
			return out, nil
		},
		transcript: func(ctx context.Context, id string) (string, error) {
			resp, err := gen.GetTeamSession(ctx, manager, id)
			if err != nil || resp.Session == nil || resp.Session.TranscriptPath == nil {
				return "", errors.New("no recorded transcript")
			}
			return *resp.Session.TranscriptPath, nil
		},
		read: func(recorded string, cwds []string) (string, error) {
			return modelreport.ReadRecorded(recorded, cwds, modelreport.DefaultRoots())
		},
		report: func(ctx context.Context, in gqltypes.ReportHostSessionModelInput) (bool, error) {
			resp, err := gen.ReportHostSessionModel(ctx, srv.client, &in)
			if err != nil {
				return false, err
			}
			return resp.ReportHostSessionModel.Applied, nil
		},
		now:   time.Now,
		store: loadReportedModels(modelStorePath(cfg)),
		log:   func(format string, args ...any) { _, _ = fmt.Fprintf(errOut, format+"\n", args...) },
	})
}

// modelStorePath is the file of confirmed models, beside the host state; "" (no state file) keeps nothing between passes.
func modelStorePath(cfg *hostpoller.Config) string {
	if cfg.StateFile == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cfg.StateFile), "session-models.json")
}
