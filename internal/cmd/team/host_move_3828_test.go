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
	t.Run("a named --workdir", func(t *testing.T) {
		own := ownSettings()
		own["model"], own["effort"] = nil, nil
		p := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true},
			rows: map[string]map[string]any{"m1": own}, live: true, trees: []string{"repo/other"}}
		m := newMoveMachine(t)
		m.bind(t)
		seamMove(t, m.tree, stepIdle)
		if _, err := runMove(t, p.serve(t).URL, "--config", m.config, "--workdir", "repo/other", "--yes"); err != nil {
			t.Fatalf("%v (%s)", err, p.log())
		}
		want := map[string]any{"workdir": "repo/other", "family": "codex", "model": nil, "effort": nil, "accountProfile": "team-b"}
		if !reflect.DeepEqual(p.rows["m1"], want) {
			t.Errorf("m1 = %v, want %v", p.rows["m1"], want)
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
	for _, want := range []string{"between a run's read of the mark and its clear is cleared too", "A mark someone else set is left as it is"} {
		if !strings.Contains(long, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}
