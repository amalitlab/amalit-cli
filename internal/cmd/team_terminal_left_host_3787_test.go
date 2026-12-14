package cmd

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// cli#3787 (epic hadron-server#6399): after a worker moves host, the roster
// keeps the old host's terminal report, and a host that runs no sweep reads
// `stale`. The TERMINAL label (and the all-stale note) must say what is true;
// the raw report in --json is untouched.

const (
	leftHostAssignedH2 = `{"data":{"hostSetup":{"source":"SERVER","assignments":[{"id":"a1","hostId":"h2","workerId":"w-Ann","worker":{"name":"Ann"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`
	leftHostAssignedH1 = `{"data":{"hostSetup":{"source":"SERVER","assignments":[{"id":"a1","hostId":"h1","workerId":"w-Ann","worker":{"name":"Ann"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`
	sweepRunsNone      = `{"data":{"hostSweepRuns":[]}}`
	sweepRunsSome      = `{"data":{"hostSweepRuns":[{"id":"r1","hostId":"h1","runId":"x","startedAt":"2026-12-13T00:00:00Z","endedAt":"2026-12-13T00:00:05Z","mode":"APPLY","planned":0,"applied":0,"skipped":0,"failed":0,"recordedAt":"2026-12-13T00:00:05Z","lines":[]}]}}`
	sweepModeApply     = `{"data":{"app":{"sweepMode":"APPLY"}}}`
)

func hostRegs3787(workers ...string) string {
	ws := []string{}
	for _, w := range workers {
		ws = append(ws, `{"workerId":"`+w+`","worker":{"id":"`+w+`","urn":"u","name":"n"},"family":"claude","worktrees":[]}`)
	}
	return `{"data":{"hostRegistrations":[{"hostId":"h1","label":"alpha","pollIntervalSeconds":60,"registeredAt":"2026-12-01T00:00:00Z","refreshedAt":"2026-12-13T00:00:00Z","live":true,"workers":[` + strings.Join(ws, ",") + `]}]}}`
}

// rosterWith3787 runs `team roster` with the host reads staged on top of one
// row per (name, terminal) pair.
func rosterWith3787(t *testing.T, host map[string]string, rows [][2]string) string {
	t.Helper()
	rs := []string{}
	for _, r := range rows {
		rs = append(rs, withTerminal(rosterRow993(r[0], "AVAILABLE", true, "null", "null"), r[1]))
	}
	resp := rosterResponses993(rs...)
	for k, v := range host {
		resp[k] = v
	}
	_, out, err := runTeamTask(t, resp, "team", "roster")
	if err != nil {
		t.Fatalf("roster: %v\n%s", err, out)
	}
	return out
}

var hostOps3787 = []string{"TeamHostSetup", "HostRegistrations", "HostSweepRuns", "GetAppSweepMode"}

func rosterCalls3787(t *testing.T, host map[string]string, rows [][2]string, args ...string) (*[]attnCall, string) {
	t.Helper()
	rs := []string{}
	for _, r := range rows {
		rs = append(rs, withTerminal(rosterRow993("Ann", "AVAILABLE", true, "null", "null"), r[1]))
	}
	resp := rosterResponses993(rs...)
	for k, v := range host {
		resp[k] = v
	}
	calls, out, err := runTeamTask(t, resp, append([]string{"team", "roster"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return calls, out
}

func cell3787(t *testing.T, out, name string) string {
	return rosterCell(t, out, name, "TERMINAL", "ROLE")
}

var (
	freshIdle3787 = func() string { return terminalJSON("idle", "empty", "", 3*time.Minute+10*time.Second) }
	staleIdle3787 = func() string { return terminalJSON("idle", "empty", "", 8*time.Hour+time.Minute) }
)

// Item 1, SERVER: a report from a host the worker is not assigned to no longer
// decides the cell: it reads like no report, fresh or stale.
func TestRosterIgnoresReportFromHostLeft3787Server(t *testing.T) {
	for name, term := range map[string]string{"fresh": freshIdle3787(), "stale": staleIdle3787()} {
		t.Run(name, func(t *testing.T) {
			out := rosterWith3787(t, map[string]string{"TeamHostSetup": leftHostAssignedH2, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply},
				[][2]string{{"Ann", term}})
			if got := cell3787(t, out, "Ann"); got != "—" {
				t.Errorf("TERMINAL = %q, want — (the report is from a host Ann left):\n%s", got, out)
			}
		})
	}
	t.Run("still assigned keeps the report", func(t *testing.T) {
		out := rosterWith3787(t, map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply},
			[][2]string{{"Ann", freshIdle3787()}})
		if got := cell3787(t, out, "Ann"); got != "idle (3m)" {
			t.Errorf("TERMINAL = %q, want idle (3m)", got)
		}
	})
}

// Item 1, HOST: the workers a host runs are those its registration lists.
func TestRosterIgnoresReportFromHostLeft3787Host(t *testing.T) {
	setupHost := `{"data":{"hostSetup":{"source":"HOST","assignments":[]}}}`
	base := func(regs string) map[string]string {
		return map[string]string{"TeamHostSetup": setupHost, "HostRegistrations": regs, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply}
	}
	cases := []struct{ name, regs, want string }{
		{"registration no longer lists the worker", hostRegs3787("w-Bea"), "—"},
		{"registration lists the worker", hostRegs3787("w-Ann"), "idle (3m)"},
		{"host has no registration at all", `{"data":{"hostRegistrations":[]}}`, "—"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := rosterWith3787(t, base(tc.regs), [][2]string{{"Ann", freshIdle3787()}})
			if got := cell3787(t, out, "Ann"); got != tc.want {
				t.Errorf("TERMINAL = %q, want %q:\n%s", got, tc.want, out)
			}
		})
	}
}

// Item 2 and 3: `no sweep` replaces `stale` only, and only for a host that runs
// no sweep; a null sweepMode is unknown, not OFF.
func TestRosterNoSweep3787(t *testing.T) {
	notFound := gqlErrorJSON("HOST_NOT_FOUND")
	nullMode := `{"data":{"app":{"sweepMode":null}}}`
	offMode := `{"data":{"app":{"sweepMode":"OFF"}}}`
	cases := []struct {
		name, runs, mode, term, want string
	}{
		{"no recorded run, stale report", sweepRunsNone, sweepModeApply, staleIdle3787(), "no sweep"},
		{"HOST_NOT_FOUND is no run, not a failure", notFound, sweepModeApply, staleIdle3787(), "no sweep"},
		{"sweepMode OFF, stale report", sweepRunsSome, offMode, staleIdle3787(), "no sweep"},
		{"a host that reported and stopped stays stale", sweepRunsSome, sweepModeApply, staleIdle3787(), "stale (8h)"},
		{"null sweepMode is not OFF", sweepRunsSome, nullMode, staleIdle3787(), "stale (8h)"},
		{"no sweep never hides a fresh report (no run)", sweepRunsNone, sweepModeApply, freshIdle3787(), "idle (3m)"},
		{"no sweep never hides a fresh report (OFF)", sweepRunsSome, offMode, freshIdle3787(), "idle (3m)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := rosterWith3787(t, map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": tc.runs, "GetAppSweepMode": tc.mode},
				[][2]string{{"Ann", tc.term}})
			if got := cell3787(t, out, "Ann"); got != tc.want {
				t.Errorf("TERMINAL = %q, want %q:\n%s", got, tc.want, out)
			}
		})
	}
}

// no sweep replaces stale only: beside a stale row of the same host, a fresh
// report is shown as it is (the classifier's own guard, not only the load's).
func TestRosterNoSweepBesideAFreshReportOfTheSameHost3787(t *testing.T) {
	both := `{"data":{"hostSetup":{"source":"SERVER","assignments":[` +
		`{"id":"a1","hostId":"h1","workerId":"w-Ann","worker":{"name":"Ann"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"},` +
		`{"id":"a2","hostId":"h1","workerId":"w-Bea","worker":{"name":"Bea"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`
	out := rosterWith3787(t, map[string]string{"TeamHostSetup": both, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": sweepModeApply},
		[][2]string{{"Ann", staleIdle3787()}, {"Bea", freshIdle3787()}})
	if a, b := cell3787(t, out, "Ann"), cell3787(t, out, "Bea"); a != "no sweep" || b != "idle (3m)" {
		t.Errorf("Ann = %q, Bea = %q, want no sweep and idle (3m):\n%s", a, b, out)
	}
	// Same with a recorded run and sweepMode OFF: the OFF condition is loaded
	// (a stale row asks for it) and still must not hide the fresh row.
	out = rosterWith3787(t, map[string]string{"TeamHostSetup": both, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": `{"data":{"app":{"sweepMode":"OFF"}}}`},
		[][2]string{{"Ann", staleIdle3787()}, {"Bea", freshIdle3787()}})
	if a, b := cell3787(t, out, "Ann"), cell3787(t, out, "Bea"); a != "no sweep" || b != "idle (3m)" {
		t.Errorf("OFF: Ann = %q, Bea = %q, want no sweep and idle (3m):\n%s", a, b, out)
	}
}

// If a read fails, is refused or answers null, keep today's label rather than
// guess (gate note 3).
func TestRosterKeepsTodaysLabelWhenAReadFails3787(t *testing.T) {
	denied := gqlErrorJSON("PERMISSION_DENIED")
	cases := []struct {
		name string
		host map[string]string
	}{
		{"hostSetup refused", map[string]string{"TeamHostSetup": denied, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": sweepModeApply}},
		{"hostSetup null", map[string]string{"TeamHostSetup": `{"data":{"hostSetup":null}}`, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": sweepModeApply}},
		{"hostSweepRuns refused", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": denied, "GetAppSweepMode": sweepModeApply}},
		{"hostSweepRuns null", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": `{"data":{"hostSweepRuns":null}}`, "GetAppSweepMode": sweepModeApply}},
		{"sweepMode refused and no run known", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": denied, "GetAppSweepMode": denied}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := rosterWith3787(t, tc.host, [][2]string{{"Ann", staleIdle3787()}})
			if got := cell3787(t, out, "Ann"); got != "stale (8h)" {
				t.Errorf("TERMINAL = %q, want today's stale (8h):\n%s", got, out)
			}
		})
	}
	// assignments absent/null is unknown, not "nothing assigned": [] is the
	// authoritative empty list (a worker left every host).
	t.Run("assignments null keeps the report", func(t *testing.T) {
		out := rosterWith3787(t, map[string]string{"TeamHostSetup": `{"data":{"hostSetup":{"source":"SERVER","assignments":null}}}`, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply},
			[][2]string{{"Ann", freshIdle3787()}})
		if got := cell3787(t, out, "Ann"); got != "idle (3m)" {
			t.Errorf("TERMINAL = %q, want idle (3m)", got)
		}
	})
	t.Run("assignments [] is a real empty answer", func(t *testing.T) {
		out := rosterWith3787(t, map[string]string{"TeamHostSetup": `{"data":{"hostSetup":{"source":"SERVER","assignments":[]}}}`, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply},
			[][2]string{{"Ann", freshIdle3787()}})
		if got := cell3787(t, out, "Ann"); got != "—" {
			t.Errorf("TERMINAL = %q, want —", got)
		}
	})
	t.Run("HOST source with the registrations unreadable keeps a fresh report", func(t *testing.T) {
		out := rosterWith3787(t, map[string]string{"TeamHostSetup": `{"data":{"hostSetup":{"source":"HOST","assignments":[]}}}`, "HostRegistrations": denied, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply},
			[][2]string{{"Ann", freshIdle3787()}})
		if got := cell3787(t, out, "Ann"); got != "idle (3m)" {
			t.Errorf("TERMINAL = %q, want idle (3m)", got)
		}
	})
}

// Peter's ruling on LOCAL F1 (chat #179826): when ANY assignment or sweep read
// failed or was refused, the label stays what it is today for the row, even if
// another read succeeded and points at no sweep or a host the worker left. A
// null sweepMode WITHOUT an error is withheld, not failed.
func TestRosterAnyFailedReadKeepsTodaysLabel3787(t *testing.T) {
	denied := gqlErrorJSON("PERMISSION_DENIED")
	nullMode := `{"data":{"app":{"sweepMode":null}}}`
	offMode := `{"data":{"app":{"sweepMode":"OFF"}}}`
	cases := []struct {
		name string
		host map[string]string
		term string
		want string
	}{
		{"assignments failed, no runs on record", map[string]string{"TeamHostSetup": denied, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": sweepModeApply}, staleIdle3787(), "stale (8h)"},
		{"worker left the host, runs read failed", map[string]string{"TeamHostSetup": leftHostAssignedH2, "HostSweepRuns": denied, "GetAppSweepMode": sweepModeApply}, freshIdle3787(), "idle (3m)"},
		{"worker left the host, sweepMode read failed", map[string]string{"TeamHostSetup": leftHostAssignedH2, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": denied}, freshIdle3787(), "idle (3m)"},
		{"runs failed with sweepMode OFF", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": denied, "GetAppSweepMode": offMode}, staleIdle3787(), "stale (8h)"},
		{"no runs on record but sweepMode read failed", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": denied}, staleIdle3787(), "stale (8h)"},
		{"sweepMode null with no error, empty runs: still no sweep", map[string]string{"TeamHostSetup": leftHostAssignedH1, "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": nullMode}, staleIdle3787(), "no sweep"},
		{"every read answers: the left host still reads as a dash", map[string]string{"TeamHostSetup": leftHostAssignedH2, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply}, freshIdle3787(), "—"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := rosterWith3787(t, tc.host, [][2]string{{"Ann", tc.term}})
			if got := cell3787(t, out, "Ann"); got != tc.want {
				t.Errorf("TERMINAL = %q, want %q:\n%s", got, tc.want, out)
			}
		})
	}
}

// Ignored reports (and no-sweep rows) stay out of the all-stale note's count.
func TestAllStaleNoteIgnoresLeftHostReports3787(t *testing.T) {
	host := map[string]string{"TeamHostSetup": `{"data":{"hostSetup":{"source":"SERVER","assignments":[` +
		`{"id":"a1","hostId":"h1","workerId":"w-Ann","worker":{"name":"Ann"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"},` +
		`{"id":"a2","hostId":"h2","workerId":"w-Bea","worker":{"name":"Bea"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`,
		"HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply}
	stale := staleIdle3787()
	// Ann: stale on h1, assigned there. Bea: stale on h1, but now assigned to h2 (left).
	out := rosterWith3787(t, host, [][2]string{{"Ann", stale}, {"Bea", stale}})
	if !strings.Contains(out, "terminal reports: all 1 are stale") {
		t.Errorf("the note must count only the kept report (all 1), not the ignored one:\n%s", out)
	}
	// Both left h1: nothing kept, so no note at all.
	host["TeamHostSetup"] = leftHostAssignedH2
	out = rosterWith3787(t, host, [][2]string{{"Ann", stale}, {"Bea", stale}})
	if strings.Contains(out, "terminal reports:") {
		t.Errorf("every report is ignored: there is nothing to call stale:\n%s", out)
	}
	// A fresh kept report means the sweep is alive, as before.
	host["TeamHostSetup"] = `{"data":{"hostSetup":{"source":"SERVER","assignments":[` +
		`{"id":"a1","hostId":"h1","workerId":"w-Ann","worker":{"name":"Ann"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"},` +
		`{"id":"a2","hostId":"h1","workerId":"w-Bea","worker":{"name":"Bea"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`
	out = rosterWith3787(t, host, [][2]string{{"Ann", stale}, {"Bea", freshIdle3787()}})
	if strings.Contains(out, "terminal reports:") {
		t.Errorf("a fresh kept report: no whole-report note:\n%s", out)
	}
	// A no-sweep row is not a stopped sweep either.
	host["TeamHostSetup"] = leftHostAssignedH1
	host["HostSweepRuns"] = sweepRunsNone
	out = rosterWith3787(t, host, [][2]string{{"Ann", stale}})
	if cell3787(t, out, "Ann") != "no sweep" || strings.Contains(out, "terminal reports:") {
		t.Errorf("a no-sweep row is not counted as a stopped sweep:\n%s", out)
	}
}

// The raw report stays in --json exactly as the server sent it (cli#3784 reads
// it after an unassign).
func TestRosterJSONKeepsRawReportOfHostLeft3787(t *testing.T) {
	term := staleIdle3787()
	staged := map[string]string{"TeamHostSetup": leftHostAssignedH2, "HostSweepRuns": sweepRunsSome, "GetAppSweepMode": sweepModeApply}
	calls, out := rosterCalls3787(t, staged, [][2]string{{"Ann", term}}, "--json")
	// --json carries the report as the server sent it, whatever the host says,
	// and reads no host context at all.
	for _, c := range *calls {
		for _, op := range hostOps3787 {
			if c.Op == op {
				t.Errorf("--json must not read host context, but sent %s", op)
			}
		}
	}
	var got struct {
		Workers []struct {
			Terminal json.RawMessage `json:"terminal"`
		} `json:"workers"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Workers) != 1 {
		t.Fatalf("%v: %s", err, out)
	}
	var have, want map[string]any
	if err := json.Unmarshal(got.Workers[0].Terminal, &have); err != nil {
		t.Fatalf("terminal must stay in --json: %v %s", err, out)
	}
	_ = json.Unmarshal([]byte(term), &want)
	want["stale"] = true // the one field the CLI computes (cli#1856)
	hb, _ := json.Marshal(have)
	wb, _ := json.Marshal(want)
	if string(hb) != string(wb) {
		t.Errorf("terminal changed:\n have %s\n want %s", hb, wb)
	}
}

// `team worker get` uses the same rule on its terminal line.
func TestWorkerGetTerminalLeftHostAndNoSweep3787(t *testing.T) {
	assigned := func(host string) string {
		return `{"data":{"hostSetup":{"source":"SERVER","assignments":[{"id":"a1","hostId":"` + host + `","workerId":"` + profileHexID + `","worker":{"name":"Iris"},"workdir":"/w","family":"claude","model":null,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}]}}}`
	}
	term := func(s string) string { return `{"data":{"worker":{"terminal":` + s + `}}}` }
	cases := []struct {
		name, setup, runs, term, want string
	}{
		{"left the host", assigned("h2"), sweepRunsSome, term(freshIdle3787()), "\n  terminal: —\n"},
		{"no sweep", assigned("h1"), sweepRunsNone, term(staleIdle3787()), "terminal: no sweep — host alpha, prompt empty"},
		{"still there, stopped", assigned("h1"), sweepRunsSome, term(staleIdle3787()), "terminal: stale (8h) — host alpha, prompt empty"},
		{"fresh is never hidden", assigned("h1"), sweepRunsNone, term(freshIdle3787()), "terminal: idle (3m) — host alpha, prompt empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := terminalWorkerGetWith3787(t, map[string]string{"GetWorkerTerminal": tc.term, "TeamHostSetup": tc.setup, "HostSweepRuns": tc.runs, "GetAppSweepMode": sweepModeApply})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("want %q in:\n%s", tc.want, out)
			}
		})
	}
	t.Run("--json keeps the raw report and reads no host context", func(t *testing.T) {
		raw := staleIdle3787()
		out, ops, err := terminalWorkerGetOps3787(t, map[string]string{"GetWorkerTerminal": term(raw), "TeamHostSetup": assigned("h2"), "HostSweepRuns": sweepRunsNone, "GetAppSweepMode": sweepModeApply}, "--json")
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range ops {
			for _, h := range hostOps3787 {
				if op == h {
					t.Errorf("--json must not read host context, but sent %s", op)
				}
			}
		}
		var got struct {
			Terminal map[string]any `json:"terminal"`
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil || got.Terminal == nil {
			t.Fatalf("terminal must stay in --json: %v %s", err, out)
		}
		_ = json.Unmarshal([]byte(raw), &want)
		want["stale"] = true
		hb, _ := json.Marshal(got.Terminal)
		wb, _ := json.Marshal(want)
		if string(hb) != string(wb) {
			t.Errorf("terminal changed:\n have %s\n want %s", hb, wb)
		}
	})
}

func terminalWorkerGetWith3787(t *testing.T, staged map[string]string, args ...string) (string, error) {
	out, _, err := terminalWorkerGetOps3787(t, staged, args...)
	return out, err
}

func terminalWorkerGetOps3787(t *testing.T, staged map[string]string, args ...string) (string, []string, error) {
	t.Helper()
	teamGitDir(t)
	var mu sync.Mutex
	var ops []string
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		mu.Lock()
		ops = append(ops, op)
		mu.Unlock()
		if r, ok := staged[op]; ok {
			return r
		}
		switch op {
		case "GetWorker":
			return `{"data":{"worker":` + strings.Replace(profileWorkerJSON, `"hasLiveSession":null`, `"hasLiveSession":true`, 1) + `}}`
		case "GetWorkerProfile":
			return profileNames
		case "TeamAppIdentity":
			return teamAppIdentityJSON
		}
		return ""
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"team", "worker", "get", profileHexID}, args...), "--server", gql.URL))
	err := root.Execute()
	mu.Lock()
	defer mu.Unlock()
	return out.String(), append([]string(nil), ops...), err
}
