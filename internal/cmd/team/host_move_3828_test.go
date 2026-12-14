package team

// `team host move` follow-ups (hadron-cli#3828).

import (
	"reflect"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
)

// ownSettings is a target assignment that differs from the source's in every
// profile field.
func ownSettings() map[string]any {
	return map[string]any{"workdir": "repo/iris", "family": "codex", "model": "gpt-5", "effort": "low", "accountProfile": "team-b"}
}

// A target that already had the worker keeps its own settings, however far the
// source run got before giving up with nothing stopped.
func TestHostMoveKeepsTheTargetsOwnSettings3828(t *testing.T) {
	for name, set := range map[string]func(*movePlatform){
		"the unassign is refused": func(p *movePlatform) { p.refuseUnassign = true },
		"the source goes deaf after the unassign": func(p *movePlatform) {
			p.deafAfterUnassign = true
		},
		"the run succeeds": func(*movePlatform) {},
	} {
		t.Run("config source, "+name, func(t *testing.T) {
			p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
				rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}}
			set(p)
			m := newMoveMachine(t)
			m.bind(t)
			procs := seamMove(t, m.tree, stepIdle)
			_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--report-timeout", "50ms", "--yes")
			if ok := name == "the run succeeds"; ok != (err == nil) || ok != (len(procs.stopped) == 1) {
				t.Fatalf("err %v stopped %v (%s)", err, procs.stopped, p.log())
			}
			if !reflect.DeepEqual(p.rows["m1"], ownSettings()) {
				t.Errorf("m1 = %v, want %v", p.rows["m1"], ownSettings())
			}
		})
	}
	// With no --workdir the target's own worktree is the move's, not the
	// source's.
	t.Run("another worktree name on the target", func(t *testing.T) {
		own := ownSettings()
		own["workdir"] = "repo/other"
		p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
			rows: map[string]map[string]any{"m1": own}, live: true, trees: []string{"repo/other"}}
		m := newMoveMachine(t)
		m.bind(t)
		seamMove(t, m.tree, stepIdle)
		if _, err := runMove(t, p.serve(t).URL, "--config", m.config, "--yes"); err != nil {
			t.Fatalf("%v (%s)", err, p.log())
		}
		if p.rows["m1"]["workdir"] != "repo/other" || p.rows["m1"]["model"] != "gpt-5" {
			t.Errorf("m1 = %v", p.rows["m1"])
		}
	})
	t.Run("joined source", func(t *testing.T) {
		w := newBackWorld(t)
		w.platform.assigned["m1"], w.platform.ignoresHold = true, true
		w.platform.rows = map[string]map[string]any{"m1": ownSettings()}
		_, err := w.run("--report-for", "50ms", "--yes")
		if err == nil || len(w.procs.stopped) != 0 {
			t.Fatalf("err %v stopped %v", err, w.procs.stopped)
		}
		if !reflect.DeepEqual(w.platform.rows["m1"], ownSettings()) {
			t.Errorf("m1 = %v, want %v", w.platform.rows["m1"], ownSettings())
		}
	})
	// A --workdir the person named is written, and nothing else of the target's
	// changes; a replace drops whatever it is not sent.
	for name, c := range map[string]struct {
		unset, refused bool
	}{
		"a named --workdir":                          {},
		"a named --workdir, fields unset":            {unset: true},
		"a named --workdir stays after a failed run": {refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			own, want := ownSettings(), ownSettings()
			if c.unset {
				own["model"], own["effort"], want["model"], want["effort"] = nil, nil, nil, nil
			}
			want["workdir"] = "repo/other"
			p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
				rows: map[string]map[string]any{"m1": own}, live: true, trees: []string{"repo/other"}, refuseUnassign: c.refused}
			m := newMoveMachine(t)
			m.bind(t)
			seamMove(t, m.tree, stepIdle)
			_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--workdir", "repo/other", "--yes")
			if (err != nil) != c.refused {
				t.Fatalf("err %v (%s)", err, p.log())
			}
			if !reflect.DeepEqual(p.rows["m1"], want) {
				t.Errorf("m1 = %v, want %v", p.rows["m1"], want)
			}
		})
	}
}

// The target's assignment is what the run leaves in place, so it is read again
// before the source is touched: one removed or moved since the preflight stops
// the run with the source still assigned and its agent running.
func TestHostMoveRereadsTheTargetsAssignment3828(t *testing.T) {
	removed := func(p *movePlatform) { p.assigned["m1"] = false }
	moved := func(p *movePlatform) { p.rows["m1"]["workdir"] = "repo/elsewhere" }
	reprofiled := func(p *movePlatform) { p.rows["m1"]["accountProfile"] = "team-c" }
	for name, c := range map[string]struct {
		change func(*movePlatform)
		args   []string
		held   bool
	}{
		"removed":                                 {change: removed},
		"removed, with a --workdir":               {change: removed, args: []string{"--workdir", "repo/other"}},
		"moved to another worktree":               {change: moved, held: true},
		"given another account":                   {change: reprofiled, held: true},
		"given another account, with a --workdir": {change: reprofiled, args: []string{"--workdir", "repo/other"}, held: true},
	} {
		t.Run("config source, "+name, func(t *testing.T) {
			p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
				rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris", "repo/other"}}
			p.onHold = func() { c.change(p) }
			m := newMoveMachine(t)
			m.bind(t)
			procs := seamMove(t, m.tree, stepIdle)
			_, err := runMove(t, p.serve(t).URL, append([]string{"--config", m.config, "--yes"}, c.args...)...)
			if exitcode.FromError(err) != exitcode.Conflict || len(procs.stopped) != 0 {
				t.Fatalf("err %v stopped %v (%s)", err, procs.stopped, p.log())
			}
			if w := strings.Join(p.writes(), " "); strings.Contains(w, "TeamHostAssignWithProfile") || strings.Contains(w, "TeamHostUnassign") {
				t.Errorf("wrote %s", w)
			}
			want := "was changed while this run was under way"
			if !c.held {
				want = "was removed while this run was under way"
			}
			if msg := err.Error(); !strings.Contains(msg, want) || strings.Contains(msg, "is marked leave-alone") != c.held {
				t.Errorf("message: %s", msg)
			}
			// With no target left nothing can relaunch, so the mark comes off.
			if p.held != c.held {
				t.Errorf("held = %t, want %t: %v", p.held, c.held, err)
			}
		})
	}
	t.Run("joined source, removed", func(t *testing.T) {
		w := newBackWorld(t)
		w.platform.assigned["m1"] = true
		w.platform.rows = map[string]map[string]any{"m1": ownSettings()}
		w.platform.onHold = func() { removed(w.platform) }
		_, err := w.run("--report-for", "50ms", "--yes")
		if exitcode.FromError(err) != exitcode.Conflict || len(w.procs.stopped) != 0 || w.platform.held {
			t.Fatalf("err %v stopped %v held %t", err, w.procs.stopped, w.platform.held)
		}
	})
}

// A credential for --from that was stored for another server is said to be one,
// naming --server, and no URL is printed.
func TestHostMoveNamesServerForAnotherEndpointsCredential3828(t *testing.T) {
	w := newBackWorld(t)
	store, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Remove(w.url, "app1"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(hostcred.Entry{Server: "https://someone:pa55word@elsewhere.example/graphql?token=qu3ry#fr4gment", AppID: "app1", HostID: "orca1", Key: "hdr_app_joinedhostkey"}); err != nil {
		t.Fatal(err)
	}
	store.Unlock()
	_, err = w.run("--yes")
	if exitcode.FromError(err) != exitcode.NotFound || len(w.platform.writes()) != 0 {
		t.Fatalf("err %v writes %v", err, w.platform.writes())
	}
	msg := err.Error()
	for _, want := range []string{"for another server", "--server"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in: %s", want, msg)
		}
	}
	for _, leak := range []string{"someone", "pa55word", "elsewhere", "qu3ry", "fr4gment", "hdr_app_", "://"} {
		if strings.Contains(msg, leak) {
			t.Errorf("printed %q in: %s", leak, msg)
		}
	}
}

// The mark is read and then cleared, so the help does not promise that
// another's mark is never lost (hadron-server#6429).
func TestHostMoveHelpStatesTheClearingWindow3828(t *testing.T) {
	long := strings.Join(strings.Fields(newCmdTeamHostMove(&cmdutil.Factory{}).Long), " ")
	for _, want := range []string{"between a run's read of the mark and its clear is cleared too", "A mark someone else set is left as it is", "removing or changing the target's assignment after that read is not seen"} {
		if !strings.Contains(long, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

// A repeat run after the unassign has only the target's record, whose family is
// the target's own: the advice to give up the move does not offer it as the
// source's.
func TestHostMoveDoesNotCallTheTargetsFamilyTheSources3828(t *testing.T) {
	p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
		rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: true}
	m := newMoveMachine(t)
	m.bind(t)
	seamMove(t, m.tree, stepIdle)
	url := p.serve(t).URL
	args := []string{"--config", m.config, "--report-timeout", "50ms", "--yes"}
	_, err := runMove(t, url, args...)
	if err == nil || !strings.Contains(err.Error(), "--workdir repo/iris --family claude") {
		t.Fatalf("the source was read, so its family is printed: %v", err)
	}
	_, err = runMove(t, url, append(args, "--from-workdir", "repo/iris")...)
	if err == nil {
		t.Fatalf("the repeat run succeeded (%s)", p.log())
	}
	msg := err.Error()
	for _, want := range []string{"--workdir repo/iris", "--family '<the-family-it-had-on-the-source>'", "it had there"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in: %s", want, msg)
		}
	}
	if strings.Contains(msg, "codex") {
		t.Errorf("offers the target's family: %s", msg)
	}
}

// Another server is named only for this host and App: a credential stored for a
// different one still reads as none held.
func TestHostMoveHoldsNoCredentialForAnotherHostOrApp3828(t *testing.T) {
	for name, e := range map[string]hostcred.Entry{
		"another host": {AppID: "app1", HostID: "other-host"},
		"another App":  {AppID: "app2", HostID: "orca1"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBackWorld(t)
			store, err := hostcred.Lock()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Remove(w.url, "app1"); err != nil {
				t.Fatal(err)
			}
			e.Server, e.Key = "https://elsewhere.example/graphql", "hdr_app_joinedhostkey"
			if err := store.Put(e); err != nil {
				t.Fatal(err)
			}
			store.Unlock()
			_, err = w.run("--yes")
			if exitcode.FromError(err) != exitcode.NotFound || !strings.Contains(err.Error(), "holds no host credential") {
				t.Errorf("err %v", err)
			}
		})
	}
}

// With no assignment left on the source either, its agent may still run and only
// the mark keeps the next assignment from launching a second one, so it stays
// and the message says how to go on under it.
func TestHostMoveKeepsTheMarkWhenNoAssignmentIsLeft3828(t *testing.T) {
	restore := "`hadron team host assign wkr1 --host m1 --workdir repo/iris --family codex --app app1"
	check := func(t *testing.T, p *movePlatform, err error) {
		t.Helper()
		if exitcode.FromError(err) != exitcode.Conflict || !p.held {
			t.Fatalf("err %v held %t (%s)", err, p.held, p.log())
		}
		msg := err.Error()
		for _, want := range []string{"was removed while this run was under way", "stays marked leave-alone", restore, "--from-workdir repo/iris"} {
			if !strings.Contains(msg, want) {
				t.Errorf("missing %q in: %s", want, msg)
			}
		}
		for _, bad := range []string{"its assignment and the hold were left", "host unassign"} {
			if strings.Contains(msg, bad) {
				t.Errorf("says %q: %s", bad, msg)
			}
		}
	}
	// An earlier run unassigned the source and did not stop its agent.
	t.Run("a repeat run", func(t *testing.T) {
		p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
			rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}, deafAfterUnassign: true}
		m := newMoveMachine(t)
		m.bind(t)
		procs := seamMove(t, m.tree, stepIdle)
		url := p.serve(t).URL
		args := []string{"--config", m.config, "--report-timeout", "50ms", "--yes"}
		if _, err := runMove(t, url, args...); err == nil || p.assigned["orca1"] || !p.held {
			t.Fatalf("setup: err %v (%s)", err, p.log())
		}
		p.deafAfterUnassign, p.terminal = false, ""
		p.markReads = 0 // the next run has its own preflight
		p.onHold = func() { p.assigned["m1"] = false }
		args = append(args, "--from-workdir", "repo/iris")
		_, err := runMove(t, url, args...)
		check(t, p, err)
		if len(procs.stopped) != 0 {
			t.Errorf("stopped %v", procs.stopped)
		}
		// What the message says to do finishes the move.
		p.onHold, p.assigned["m1"] = nil, true
		if _, err := runMove(t, url, args...); err != nil || p.held || len(procs.stopped) != 1 {
			t.Errorf("err %v held %t stopped %v (%s)", err, p.held, procs.stopped, p.log())
		}
	})
	t.Run("both removed during the run", func(t *testing.T) {
		p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
			rows: map[string]map[string]any{"m1": ownSettings()}, live: true, trees: []string{"repo/iris"}}
		p.onHold = func() { p.assigned["orca1"], p.assigned["m1"] = false, false }
		m := newMoveMachine(t)
		m.bind(t)
		procs := seamMove(t, m.tree, stepIdle)
		_, err := runMove(t, p.serve(t).URL, "--config", m.config, "--yes")
		check(t, p, err)
		if len(procs.stopped) != 0 {
			t.Errorf("stopped %v", procs.stopped)
		}
	})
}
