package team

// `team host move` end to end over a fake platform and a fake Orca
// (hadron-cli#3784). The order rule itself is pinned in internal/hostmove;
// these pin what each step sends and reads.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/hostpoller"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const moveWorkerURN = "hrn:worker:example.com:team:iris"

type movePlatform struct {
	mu       sync.Mutex
	ops      []string
	vars     map[string]map[string]any
	source   string          // hostSetup source
	assigned map[string]bool // host id -> assigned
	// rows holds what a host's assignment says where it is not the default:
	// what the test seeded, or what the last assign sent. As the server does, a
	// replace keeps nothing it was not sent (hadron-cli#3828).
	rows     map[string]map[string]any
	ended    bool
	live     bool
	trees    []string // the target registration's worktrees
	terminal string   // source status; "" is dark, "silent" is no source report
	// leftTab: the source's sweep cannot tell the stopped agent's tab from a
	// locked agent (hadron-cli#3903).
	leftTab func() bool
	offline bool // the target host has not checked in
	reports int
	// failAssigns is how many assign writes the server refuses first.
	failAssigns int
	// loseAssigns is how many assign writes take effect but lose their reply.
	loseAssigns int
	// refuseUnassign: the server refuses every unassign.
	refuseUnassign bool
	// nameless: the worker has no name, so its displayName is its URN
	// (amalit-server#8876, cli#4592).
	nameless bool

	// joined: orca1 runs from the platform (cli#3790), so the only reports it
	// sends for the worker are the ones the move itself sends.
	joined     bool
	held       bool   // the worker's leave-alone mark
	heldReason string // and its reason
	sent       int    // source reports stored
	sentKeys   []string
	// refuseCode refuses every source report with this code; crossed also
	// removes the source assignment, as a takeover between read and write does.
	refuseCode string
	crossed    bool
	// lostMarkReply stores the leave-alone mark and then fails the request.
	lostMarkReply bool
	// onTerminalRead runs, under mu, on each read of the source's report.
	onTerminalRead func()
	// onRelease runs, under mu, once the leave-alone mark is cleared.
	onRelease func()
	// heldAt is when the mark was written (the server's `at`); a mark a test
	// sets directly through held gets one on first read. markSeq numbers them.
	// beforeClear runs, under mu, as a clear arrives and before the server
	// judges its expectedLeaveAloneAt: the window of hadron-cli#3832.
	// oldServer rejects expectedLeaveAloneAt as an older server does.
	heldAt      string
	markSeq     int
	beforeClear func()
	oldServer   bool
	// setInputs are the inputs of every SetWorkerLeaveAlone, setAts the times
	// the server gave to the marks it stored. afterSet runs, under mu, once a
	// mark is stored, before the reply. hideAt answers a mark with no time.
	setInputs []map[string]any
	setAts    []string
	afterSet  func()
	hideAt    bool
	// ignoresHold keeps the desired state running a held worker.
	ignoresHold bool
	// createStatuses are the statuses the reads of the worktree.create answer in
	// turn, the last one from then on; none is SUCCEEDED.
	createStatuses []string
	// createSaid is the status the last of those reads answered.
	createSaid string
	// hangCreate never answers those reads.
	hangCreate bool
	// unlisted leaves orca1 out of the registrations.
	unlisted bool
	// others are further registered target hosts.
	others []string
	// failAllHosts refuses the read of every host's assignments, failMarkRead
	// that of the leave-alone mark.
	failAllHosts, failMarkRead bool
	// onHold runs, under mu, on each read of the leave-alone mark after the
	// first, which is the preflight's own: so a change it makes lands after the
	// preflight's reads and before the assign. onPreflightMark runs on the first.
	onHold, onPreflightMark func()
	markReads               int
	// onReport runs, under mu, on each source report sent.
	onReport func()
	// refuseHostKey rejects the joined host's key.
	refuseHostKey bool
	// storedAt is when the last source report was stored.
	storedAt time.Time
	// hangReport never answers a source report.
	hangReport bool
	// failRead, when set, fails the read op of host with a GraphQL error; it
	// runs under mu, so a test arms it from onHold (cli#3845).
	failRead func(op, host string) bool

	// platformTarget: m1 registers the worker only while it is assigned there
	// and has checked in since (hadron-server#4222, hadron-cli#3903), and its
	// worktrees only once a worktree.create ran. checkIns is how many
	// registration reads after the assignment pass before that check-in;
	// noCheckIn: it never comes. checkedIn is whether it came.
	platformTarget        bool
	checkIns, sinceAssign int
	noCheckIn, checkedIn  bool
	// joinedFrom and joinedTo name the joined source and its target where a
	// move goes the other way ("orca1" and "m1" by default), and extraRows are
	// hosts registered with the worker besides those.
	joinedFrom, joinedTo string
	extraRows            []string
}

// markedAt is the stored mark's time, given on first use to a mark a test set
// directly. Each mark has its own, so a replacement is told from the original.
func (p *movePlatform) markedAt() string {
	if p.heldAt == "" {
		p.markSeq++
		p.heldAt = fmt.Sprintf("2026-12-15T08:00:%02d.000Z", p.markSeq)
	}
	return p.heldAt
}

func (p *movePlatform) src() string {
	if p.joinedFrom != "" {
		return p.joinedFrom
	}
	return "orca1"
}

func (p *movePlatform) dst() string {
	if p.joinedTo != "" {
		return p.joinedTo
	}
	return "m1"
}

func (p *movePlatform) log() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.ops, " ")
}

func (p *movePlatform) writes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []string{}
	for _, op := range p.ops {
		switch op {
		case "IssueHostOperation", "TeamHostUnassign", "TeamHostAssignWithProfile", "CreateResumeClaim",
			"SetWorkerLeaveAlone(true)", "SetWorkerLeaveAlone(false)":
			out = append(out, op)
		}
	}
	return out
}

func (p *movePlatform) serve(t *testing.T) *httptest.Server {
	p.vars = map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.ops = append(p.ops, body.OperationName)
		p.vars[body.OperationName] = body.Variables
		if body.OperationName == "HealthSweepSetTerminals" {
			p.sentKeys = append(p.sentKeys, r.Header.Get("Authorization"))
			if p.onReport != nil {
				p.onReport()
			}
		}
		if h := r.Header.Get("X-Hadron-Session"); h != "" {
			t.Errorf("%s carried a worker session", body.OperationName)
		}
		host, _ := body.Variables["hostId"].(string)
		var data string
		if p.failRead != nil && p.failRead(body.OperationName, host) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"errors":[{"message":"the read failed"}]}`)
			return
		}
		switch body.OperationName {
		case "GetWorkerTerminal":
			p.reports++
			if p.onTerminalRead != nil {
				p.onTerminalRead()
			}
			host, status, reason := "orca1", "dark", `"bare_shell"`
			switch p.terminal {
			case "silent":
				host = "m1"
			case "idle":
				status, reason = "idle", "null"
			}
			if p.leftTab != nil && p.leftTab() {
				status, reason = "locked", `"unrecognized"`
			}
			// Under staffing source SERVER any host, one with a host.yaml too,
			// loses an unassigned worker from its registration at its next
			// check-in, and its sweep reports registered workers only.
			if !p.assigned["orca1"] {
				host = "m1"
			}
			if p.joined {
				// One stored report: the source run's last, else the target's own.
				host, reason = p.dst(), `"no_terminal"`
				at := "2026-01-01T00:00:00Z"
				if p.sent > 0 {
					host, reason = p.src(), `"no_agent"`
					at = p.storedAt.Format(time.RFC3339Nano)
				}
				data = fmt.Sprintf(`{"worker":{"terminal":{"host":{"id":%q,"label":%q},"status":"dark","prompt":"unknown","reason":%s,"lastTurnAt":null,"checkedAt":%q,"reportedAt":%q}}}`, host, host, reason, at, at)
				break
			}
			// Each read is a newer report, as a running sweep stores them.
			at := time.Now().UTC().Add(time.Duration(p.reports) * time.Second).Format(time.RFC3339)
			data = fmt.Sprintf(`{"worker":{"terminal":{"host":{"id":%q,"label":%q},"status":%q,"prompt":"unknown","reason":%s,"lastTurnAt":null,"checkedAt":%q,"reportedAt":%q}}}`, host, host, status, reason, at, at)
		case "GetWorker":
			data = `{"worker":{"id":"wkr1","urn":"` + moveWorkerURN + `","name":"Iris","displayName":"Iris","slug":"iris","appId":"app1","agentId":"a1"}}`
			if p.nameless {
				data = `{"worker":{"id":"wkr1","urn":"` + moveWorkerURN + `","name":null,"displayName":"` + moveWorkerURN + `","slug":"wkr1","appId":"app1","agentId":"a1"}}`
			}
		case "TeamHostSetupWithProfile":
			if host == "" && p.failAllHosts {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errors":[{"message":"every host's rows were not read"}]}`)
				return
			}
			// Without a hostId the server answers every host's rows.
			items := []map[string]any{}
			for _, id := range slices.Sorted(maps.Keys(p.assigned)) {
				if p.assigned[id] && (host == "" || id == host) {
					items = append(items, p.row(id))
				}
			}
			rows, _ := json.Marshal(items)
			data = fmt.Sprintf(`{"hostSetup":{"source":%q,"assignments":%s}}`, p.source, rows)
		case "GetTeamSession":
			ended := "null"
			if p.ended {
				ended = `"2026-12-14T00:00:00Z"`
			}
			data = `{"session":{"id":"s1","workerId":"wkr1","type":"DEVELOPER","startedAt":"2026-12-14T00:00:00Z","endedAt":` + ended + `}}`
		case "GetBoundSessionLiveness":
			data = fmt.Sprintf(`{"session":{"id":"s1","startedAt":"x","endedAt":null,"isLive":%t}}`, p.live)
		case "HostRegistrationsPage":
			trees, _ := json.Marshal(p.trees)
			row := func(id string, trees []byte) string {
				return fmt.Sprintf(`{"hostId":%q,"label":%q,"pollIntervalSeconds":30,"registeredAt":"x","refreshedAt":"x","live":%t,"workers":[{"workerId":"wkr1","workerName":"Iris","family":"claude","worktrees":%s}]}`, id, id, !p.offline, trees)
			}
			items := []string{row("m1", trees)}
			if p.platformTarget {
				if p.assigned["m1"] && !p.checkedIn && !p.noCheckIn {
					p.sinceAssign++
					p.checkedIn = p.sinceAssign > p.checkIns
				}
				if p.assigned["m1"] && p.checkedIn {
					p.ops[len(p.ops)-1] += "(m1 registers)"
				} else {
					items[0] = fmt.Sprintf(`{"hostId":"m1","label":"m1","pollIntervalSeconds":30,"registeredAt":"x","refreshedAt":"x","live":%t,"workers":[]}`, !p.offline)
				}
			}
			for _, id := range p.others {
				items = append(items, row(id, trees))
			}
			if p.joined && !p.unlisted && p.src() != "m1" {
				items = append(items, row(p.src(), []byte(`["repo/iris"]`)))
			}
			for _, id := range p.extraRows {
				items = append(items, row(id, []byte(`["repo/iris"]`)))
			}
			data = fmt.Sprintf(`{"hostRegistrationsPage":{"items":[%s],"total":%d,"hasMore":false}}`, strings.Join(items, ","), len(items))
		case "HealthSweepSetTerminals":
			if p.hangReport {
				p.mu.Unlock()
				<-r.Context().Done()
				p.mu.Lock()
				return
			}
			if p.refuseCode != "" {
				if p.crossed {
					delete(p.assigned, "orca1")
				}
				data = `{"setHostWorkerTerminals":{"stored":[],"refused":[{"worker":"wkr1","code":"` + p.refuseCode + `"}]}}`
			} else if p.assigned[p.src()] {
				p.sent++
				p.storedAt = time.Now().UTC()
				data = `{"setHostWorkerTerminals":{"stored":[{"id":"wkr1","urn":"` + moveWorkerURN + `"}],"refused":[]}}`
			} else {
				data = `{"setHostWorkerTerminals":{"stored":[],"refused":[{"worker":"wkr1","code":"WORKER_NOT_FOUND"}]}}`
			}
		case "GetWorkerLeaveAlone":
			if p.failMarkRead {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errors":[{"message":"the mark was not read"}]}`)
				return
			}
			p.markReads++
			if hook := p.onHold; p.markReads > 1 && hook != nil {
				hook()
			}
			if hook := p.onPreflightMark; p.markReads == 1 && hook != nil {
				hook()
			}
			reason, at := "null", "null"
			if p.held {
				raw, _ := json.Marshal(p.heldReason)
				reason = string(raw)
				at = fmt.Sprintf("%q", p.markedAt())
				if p.hideAt {
					at = "null"
				}
			}
			data = fmt.Sprintf(`{"worker":{"id":"wkr1","leaveAlone":%t,"leaveAloneReason":%s,"leaveAloneBy":null,"leaveAloneAt":%s}}`, p.held, reason, at)
		case "SetWorkerLeaveAlone":
			in, _ := body.Variables["input"].(map[string]any)
			on, _ := in["leaveAlone"].(bool)
			p.setInputs = append(p.setInputs, in)
			// A present null is read as absent here; the wire pin asserts the key
			// is omitted, never null, on a mark.
			expected := in["expectedLeaveAloneAt"]
			hasExpected := expected != nil
			w.Header().Set("Content-Type", "application/json")
			if hasExpected && p.oldServer {
				p.ops[len(p.ops)-1] += "(refused)"
				_, _ = io.WriteString(w, `{"errors":[{"message":"Variable \"$input\" got invalid value; Field \"expectedLeaveAloneAt\" is not defined by type \"SetWorkerLeaveAloneInput\".","extensions":{"code":"BAD_USER_INPUT"}}]}`)
				return
			}
			if !on {
				if p.beforeClear != nil {
					p.beforeClear()
				}
				// A clear naming a mark other than the stored one changes nothing.
				if hasExpected && p.held && expected != p.markedAt() {
					p.ops[len(p.ops)-1] += "(changed)"
					_, _ = io.WriteString(w, `{"errors":[{"message":"the mark changed","extensions":{"code":"WORKER_LEAVE_ALONE_CHANGED"}}],"data":null}`)
					return
				}
			}
			p.held = on
			p.heldReason, _ = in["reason"].(string)
			p.heldAt = "" // a new mark has its own time; a cleared one has none
			if p.held {
				p.setAts = append(p.setAts, p.markedAt())
				if p.afterSet != nil {
					p.afterSet()
				}
			}
			if !p.held && p.onRelease != nil {
				p.onRelease()
			}
			p.ops[len(p.ops)-1] += fmt.Sprintf("(%t)", p.held)
			if p.lostMarkReply && p.held {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			at := "null"
			if p.held {
				at = fmt.Sprintf("%q", p.setAts[len(p.setAts)-1]) // the time it stored, whatever afterSet did
			}
			data = fmt.Sprintf(`{"setWorkerLeaveAlone":{"workerId":"wkr1","leaveAlone":%t,"reason":null,"by":null,"at":%s}}`, p.held, at)
		case "IssueHostOperation":
			if p.platformTarget {
				p.trees = []string{"repo/iris"}
			}
			data = `{"issueHostOperation":` + moveOp("ISSUED") + `}`
		case "HostOperationsWithReason", "HostOperations":
			if p.hangCreate {
				p.mu.Unlock()
				<-r.Context().Done()
				p.mu.Lock()
				return
			}
			status := "SUCCEEDED"
			if n := len(p.createStatuses); n > 0 {
				status = p.createStatuses[0]
				if n > 1 {
					p.createStatuses = p.createStatuses[1:]
				}
			}
			p.createSaid = status
			data = `{"hostOperations":{"items":[` + moveOp(status) + `],"hasNextPage":false,"endCursor":null}}`
		case "TeamHostUnassign":
			if p.refuseUnassign {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errors":[{"message":"the assignment was not removed"}]}`)
				return
			}
			p.assigned[host] = false
			if in, ok := body.Variables["input"].(map[string]any); ok {
				p.assigned[fmt.Sprint(in["hostId"])] = false
				if in["hostId"] == "m1" {
					p.checkedIn, p.sinceAssign = false, 0
				}
			}
			data = `{"unassignHostWorker":true}`
		case "TeamHostAssignWithProfile":
			in, _ := body.Variables["input"].(map[string]any)
			if p.failAssigns > 0 {
				p.failAssigns--
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errors":[{"message":"the assignment was not written"}]}`)
				return
			}
			to := fmt.Sprint(in["hostId"])
			p.assigned[to] = true
			if p.rows == nil {
				p.rows = map[string]map[string]any{}
			}
			p.rows[to] = map[string]any{"workdir": in["workdir"], "family": in["family"], "model": in["model"], "effort": in["effort"], "accountProfile": in["accountProfile"]}
			if p.loseAssigns > 0 {
				p.loseAssigns--
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errors":[{"message":"the reply was lost"}]}`)
				return
			}
			data = `{"assignHostWorker":{"id":"as","hostId":"m1","workerId":"wkr1","worker":{"name":"Iris","displayName":"Iris"},"workdir":"repo/iris","family":"claude","model":"opus","effort":"high","accountProfile":"acct","createdAt":"x","updatedAt":"x"}}`
		case "HostDesiredState":
			if p.refuseHostKey && r.Header.Get("Authorization") == "Bearer hdr_app_joinedhostkey" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			rows := "[]"
			if p.assigned[host] {
				rows = `[{"workerId":"wkr1","name":"Iris","displayName":"Iris","desired":"RUNNING","reason":"LONG_LIVED","worktrees":["repo/iris"]}]`
				if p.held && !p.ignoresHold {
					rows = `[{"workerId":"wkr1","name":"Iris","displayName":"Iris","desired":null,"reason":"LEAVE_ALONE","worktrees":["repo/iris"]}]`
				}
			}
			data = fmt.Sprintf(`{"hostDesiredState":{"hostId":%q,"sweepMode":"APPLY","workers":%s}}`, host, rows)
		case "HostRelaunchSnapshot":
			// The read the repair relaunch acts on: a held worker is wanted nowhere.
			rows := "[]"
			if p.assigned[host] {
				rows = `[{"workerId":"wkr1","family":"claude","desired":"RUNNING","reason":"LONG_LIVED","openSessionId":"s1","worktrees":["repo/iris"]}]`
				if p.held {
					rows = `[{"workerId":"wkr1","family":"claude","desired":null,"reason":"LEAVE_ALONE","openSessionId":"s1","worktrees":["repo/iris"]}]`
				}
			}
			data = fmt.Sprintf(`{"myApp":{"id":"app1"},"hostDesiredState":{"hostId":%q,"sweepMode":"APPLY","workers":%s}}`, host, rows)
		case "CreateResumeClaim":
			data = `{"createResumeClaim":{"sessionId":"s1","workerId":"wkr1","expiresAt":"x"}}`
		default:
			t.Errorf("unexpected operation %q", body.OperationName)
			data = "null"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":`+data+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// row is a host's assignment as the server returns it.
func (p *movePlatform) row(host string) map[string]any {
	set, ok := p.rows[host]
	if !ok {
		set = map[string]any{"workdir": "repo/iris", "family": "claude", "model": "opus", "effort": "high", "accountProfile": "acct"}
	}
	row := map[string]any{"id": "as-" + host, "hostId": host, "workerId": "wkr1", "worker": map[string]any{"name": "Iris"}, "createdAt": "x", "updatedAt": "x"}
	maps.Copy(row, set)
	return row
}

func moveOp(status string) string {
	return `{"id":"op1","hostId":"m1","workerId":"wkr1","type":"worktree.create","status":"` + status + `","issuedBy":"MANAGER","createdAt":"x"}`
}

// moveMachine is one host: a host.yaml, and the worktree repo/iris under it.
type moveMachine struct {
	config, tree string
}

func newMoveMachine(t *testing.T) moveMachine {
	t.Helper()
	dir := t.TempDir()
	tree := filepath.Join(dir, "repo", "iris")
	if err := os.MkdirAll(filepath.Join(tree, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"key": "k\n", "host.yaml": fmt.Sprintf("app: hrn:app:example.com:team\nkey_file: key\nworktrees_root: %s\nworkers:\n  Iris:\n    family: claude\n    worktrees: [repo/iris]\n    launcher_profile: {family: claude, mode: long, account: acct}\n    disk_tmp: %s\naccount_profiles:\n  acct: {bin: claude}\norca_launch:\n  orca_bin: /usr/bin/orca\n", dir, filepath.Join(dir, "tmp"))} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := moveMachine{config: filepath.Join(dir, "host.yaml"), tree: tree}
	// The poller of this host.yaml saved the id it registered as.
	m.registered(t, "orca1")
	return m
}

func (m moveMachine) registered(t *testing.T, hostID string) {
	t.Helper()
	path := filepath.Join(filepath.Dir(m.config), "hadron-host-state.json")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"hostId":%q}`, hostID)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (m moveMachine) bind(t *testing.T) {
	t.Helper()
	raw := fmt.Sprintf(`{"workerId":%q,"sessionId":%q,"appId":"app1","server":"http://x"}`, "wkr1", "s1")
	if err := os.WriteFile(filepath.Join(m.tree, ".git", "hadron-team-session.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

type moveProcs struct {
	// mu guards the fields the fakes write on the source run's goroutine while
	// the test goroutine reads them (cli#3834); read stopped through stoppedDirs.
	mu     sync.Mutex
	agents int
	// platformPollers are running `team host run` processes with no --config.
	platformPollers []int
	stopped         []string
	launched        []hostpoller.OrcaLaunchSpec
	bindAs          func()
	// left is the screen of the tab the stopped agent left behind, nil when the
	// tab went with it; leftAgent is the agent Orca still names there.
	left      []string
	leftAgent string
	busyTab   bool     // something besides the shell runs in it
	closed    []string // terminals the run closed
}

// stoppedDirs is a copy of stopped, read under the fakes' lock.
func (p *moveProcs) stoppedDirs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.stopped...)
}

// stoppedTab answers Orca's calls once no agent runs in tree.
func (p *moveProcs) stoppedTab(tree string, argv []string) (orcaterm.Result, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.agents > 0 {
		return orcaterm.Result{}, false
	}
	result := map[string]any{}
	switch strings.Join(argv[:2], " ") {
	case "terminal list":
		terms := []map[string]any{}
		if p.left != nil && len(p.closed) == 0 {
			term := map[string]any{"handle": "term_iris", "worktreePath": tree, "connected": true, "writable": true}
			if p.leftAgent != "" {
				term["agentIdentity"] = p.leftAgent
			}
			terms = append(terms, term)
		}
		result["terminals"] = terms
	case "terminal read":
		result["terminal"] = map[string]any{"source": "screen", "tail": p.left}
	case "terminal close":
		p.closed = append(p.closed, strings.Join(argv[2:], " "))
	default:
		return orcaterm.Result{Code: 1}, true
	}
	b, _ := json.Marshal(map[string]any{"ok": true, "result": result})
	return orcaterm.Result{Stdout: string(b)}, true
}

func (p *moveProcs) closedTabs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.closed...)
}

func seamMove(t *testing.T, tree string, screen []string) *moveProcs {
	t.Helper()
	p := &moveProcs{agents: 1}
	oc, os_, ol, oi, opoll, orun, oplat, oown := hostMoveCensus, hostMoveStop, hostMoveLaunch, hostMoveCallerInside, hostMovePoll, orcaRunner, hostMovePlatform, hostMoveOwners
	opp := hostMovePlatformPollers
	t.Cleanup(func() {
		hostMoveCensus, hostMoveStop, hostMoveLaunch, hostMoveCallerInside, hostMovePoll, orcaRunner, hostMovePlatform, hostMoveOwners = oc, os_, ol, oi, opoll, orun, oplat, oown
		hostMovePlatformPollers = opp
	})
	hostMovePlatform, hostMovePoll = "linux", time.Millisecond
	hostMovePlatformPollers = func() ([]int, error) { return p.platformPollers, nil }
	hostMoveCensus = func(context.Context, string) (int, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.agents, nil
	}
	hostMoveCallerInside = func(string) (bool, error) { return false, nil }
	hostMoveOwners = func(context.Context, string) ([]hostpoller.AgentTerminal, error) {
		return []hostpoller.AgentTerminal{{PID: 7, Handle: "term_iris"}}, nil
	}
	hostMoveStop = func(_ context.Context, dir string) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.stopped, p.agents = append(p.stopped, dir), 0
		return nil
	}
	hostMoveLaunch = func(_ context.Context, _ *hostpoller.Config, spec hostpoller.OrcaLaunchSpec) error {
		p.launched = append(p.launched, spec)
		if p.bindAs != nil {
			p.bindAs()
		}
		return nil
	}
	oshell := hostMoveAtShell
	t.Cleanup(func() { hostMoveAtShell = oshell })
	hostMoveAtShell = func(string) (bool, error) { return !p.busyTab, nil }
	orca := &fakeOrcaRunner{tree: tree, screen: screen}
	orcaRunner = func(string) orcaterm.Runner {
		return func(ctx context.Context, argv []string) orcaterm.Result {
			if r, gone := p.stoppedTab(tree, argv); gone {
				return r
			}
			return orca.run(ctx, argv)
		}
	}
	return p
}

func runMove(t *testing.T, srv string, args ...string) (string, error) {
	t.Helper()
	streams, out, _ := output.Test()
	return runMoveWith(t, streams, out, srv, args...)
}

func runMoveWith(t *testing.T, streams *output.IOStreams, out *bytes.Buffer, srv string, args ...string) (string, error) {
	t.Helper()
	f := &cmdutil.Factory{IOStreams: streams, ServerFlag: srv, AppFlag: "hrn:app:example.com:team", JSON: true}
	t.Setenv("AMALIT_TOKEN", "tok")
	t.Setenv("AMALIT_CONFIG_DIR", t.TempDir())
	c := newCmdTeamHostMove(f)
	c.SetArgs(append([]string{moveWorkerURN, "--from", "orca1", "--to", "m1"}, args...))
	c.SetContext(context.Background())
	c.SilenceUsage, c.SilenceErrors = true, true
	err := c.Execute()
	return out.String(), err
}

func TestHostMoveSourceThenTarget3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true}
	srv := platform.serve(t)
	source, target := newMoveMachine(t), newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	receiptPath := filepath.Join(t.TempDir(), "r.json")

	out, err := runMove(t, srv.URL, "--config", source.config, "--repo", "owner/repo", "--receipt-out", receiptPath, "--yes")
	if err != nil {
		t.Fatalf("source: %v (%s)", err, platform.log())
	}
	if got, want := strings.Join(platform.writes(), " "), "IssueHostOperation SetWorkerLeaveAlone(true) TeamHostAssignWithProfile"; got != want {
		t.Fatalf("writes = %q, want %q", got, want)
	}
	create, _ := platform.vars["IssueHostOperation"]["input"].(map[string]any)
	args, _ := json.Marshal(create["args"])
	if create["hostId"] != "m1" || create["type"] != "worktree.create" || string(args) != `{"baseBranch":"main","branchName":"iris/iris","label":"iris","repo":"owner/repo"}` {
		t.Fatalf("create = %v args %s", create, args)
	}
	assign, _ := platform.vars["TeamHostAssignWithProfile"]["input"].(map[string]any)
	for k, want := range map[string]any{"hostId": "m1", "workdir": "repo/iris", "family": "claude", "model": "opus", "effort": "high", "accountProfile": "acct", "replace": true} {
		if assign[k] != want {
			t.Errorf("assign %s = %v, want %v", k, assign[k], want)
		}
	}
	if len(procs.stopped) != 1 || procs.stopped[0] != source.tree {
		t.Fatalf("stopped = %v", procs.stopped)
	}
	var dto map[string]any
	if err := json.Unmarshal([]byte(out), &dto); err != nil {
		t.Fatal(err)
	}
	receipt, _ := dto["receipt"].(map[string]any)
	if dto["phase"] != "source" || dto["sessionId"] != "s1" || receipt["sessionId"] != "s1" || receipt["from"] != "orca1" || receipt["sourceAssigned"] != true || dto["worktree"] != nil {
		t.Fatalf("dto = %s", out)
	}

	// The target run, on the other machine.
	platform.ops = nil
	target.registered(t, "m1")
	procs = seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	out, err = runMove(t, srv.URL, "--config", target.config, "--receipt", receiptPath, "--yes")
	if err != nil {
		t.Fatalf("target: %v (%s)", err, platform.log())
	}
	if got, want := strings.Join(platform.writes(), " "), "TeamHostUnassign SetWorkerLeaveAlone(false)"; got != want || platform.held {
		t.Fatalf("target writes = %q, want %q", got, want)
	}
	if len(procs.launched) != 1 {
		t.Fatalf("launched = %v", procs.launched)
	}
	spec := procs.launched[0]
	if spec.Dir != target.tree || !strings.Contains(strings.Join(spec.Env, "\n"), "AMALIT_LAUNCHED_WORKER=wkr1") || strings.Contains(strings.Join(spec.Env, "\n"), "AMALIT_LAUNCH_GRANT") {
		t.Fatalf("spec = %+v", spec)
	}
	// cli#3785: the agent honours the worker id only beside the server it was launched on.
	if !slices.Contains(spec.Env, "AMALIT_LAUNCHED_SERVER="+srv.URL) {
		t.Fatalf("env = %q", spec.Env)
	}
	if !strings.Contains(spec.Prompt, "amalit team session start") || !strings.Contains(spec.Prompt, "do not pass --as") {
		t.Fatalf("prompt = %q", spec.Prompt)
	}
	if !strings.Contains(out, `"launched": true`) || !strings.Contains(out, `"receipt": null`) {
		t.Fatalf("dto = %s", out)
	}
}

// A busy agent, or one holding a draft, is never stopped, and no receipt is printed.
func TestHostMoveNeverStopsAnAgentNotProvenIdle3784(t *testing.T) {
	for name, screen := range map[string][]string{"busy": stepBusy, "draft": stepDraft} {
		platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
		srv := platform.serve(t)
		source := newMoveMachine(t)
		source.bind(t)
		procs := seamMove(t, source.tree, screen)
		out, err := runMove(t, srv.URL, "--config", source.config, "--idle-timeout", "20ms", "--yes")
		if exitcode.FromError(err) != exitcode.Conflict {
			t.Fatalf("%s: err = %v", name, err)
		}
		if len(procs.stopped) != 0 || strings.Contains(out, "receipt") {
			t.Fatalf("%s: stopped %v, out %s", name, procs.stopped, out)
		}
	}
}

func TestHostMoveRefusesBeforeAnyWrite3784(t *testing.T) {
	for name, tc := range map[string]struct {
		platform func(*movePlatform)
		args     []string
		unbound  bool
		// registeredAs, when set, replaces the host id the --config poller saved.
		registeredAs   []string
		platformPoller bool
		code           int
		says           string
	}{
		"staffing source HOST":    {platform: func(p *movePlatform) { p.source = "HOST" }, args: []string{"--yes"}, code: exitcode.Conflict, says: "not SERVER"},
		"session ended":           {platform: func(p *movePlatform) { p.ended = true }, args: []string{"--yes"}, code: exitcode.Conflict, says: "has ended"},
		"not the source machine":  {args: []string{"--yes"}, unbound: true, code: exitcode.NotFound, says: "not the host it runs on"},
		"no tree and no --repo":   {args: []string{"--yes"}, code: exitcode.Usage, says: "does not register the worktree"},
		"no --yes off a terminal": {code: exitcode.Usage, says: "--yes"},
		"target host not live":    {platform: func(p *movePlatform) { p.offline, p.trees = true, []string{"repo/iris"} }, args: []string{"--yes"}, code: exitcode.Conflict, says: "has not checked in"},
		"--to is --from":          {args: []string{"--yes", "--to", "orca1"}, code: exitcode.Usage, says: "name the same host"},
		"workdir not from --repo": {args: []string{"--yes", "--repo", "o/other", "--workdir", "repo/new"}, code: exitcode.Usage, says: "--workdir"},
		// cli#3784: a source that runs from the platform may not report the worker once unassigned.
		"--config never registered":     {args: []string{"--yes"}, registeredAs: []string{""}, code: exitcode.Conflict, says: "--config"},
		"--config registered elsewhere": {args: []string{"--yes"}, registeredAs: []string{"m9"}, code: exitcode.Conflict, says: "--config"},
		"a poller with no --config":     {args: []string{"--yes"}, platformPoller: true, code: exitcode.Conflict, says: "no --config"},
	} {
		platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true}
		if tc.platform != nil {
			tc.platform(platform)
		}
		srv := platform.serve(t)
		source := newMoveMachine(t)
		if !tc.unbound {
			source.bind(t)
		}
		if tc.registeredAs != nil {
			source.registered(t, tc.registeredAs[0])
		}
		procs := seamMove(t, source.tree, stepIdle)
		if tc.platformPoller {
			procs.platformPollers = []int{4242}
		}
		_, err := runMove(t, srv.URL, append([]string{"--config", source.config}, tc.args...)...)
		if err == nil || exitcode.FromError(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
			t.Fatalf("%s: exit %d err %v", name, exitcode.FromError(err), err)
		}
		if len(platform.writes()) != 0 || len(procs.stopped) != 0 {
			t.Fatalf("%s: wrote %v, stopped %v", name, platform.writes(), procs.stopped)
		}
	}
}

func TestHostMoveTargetClaimsForALapsedSessionAndRefusesWithoutAReceipt3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true}, held: true, heldReason: backHoldReason("orca1", "s1")}
	srv := platform.serve(t)
	target := newMoveMachine(t)
	target.registered(t, "m1")
	procs := seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	procs.bindAs = func() { target.bind(t) }
	receipt := `{"version":2,"sourceAssigned":true,"appId":"app1","workerId":"wkr1","sessionId":"s1","from":"orca1","to":"m1","stoppedAt":"2026-12-14T00:00:00Z"}`
	if _, err := runMove(t, srv.URL, "--config", target.config, "--receipt", "{}", "--yes"); exitcode.FromError(err) != exitcode.Usage {
		t.Fatalf("an empty receipt must refuse: %v", err)
	}
	if len(procs.launched) != 0 {
		t.Fatal("launched without a receipt")
	}
	if _, err := runMove(t, srv.URL, "--config", target.config, "--receipt", receipt, "--yes"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(platform.writes(), " ") != "TeamHostUnassign SetWorkerLeaveAlone(false) CreateResumeClaim" || len(procs.launched) != 1 {
		t.Fatalf("writes %v launched %d", platform.writes(), len(procs.launched))
	}
}

// Acceptance 3 on the wire: no source report before the first write, and a
// source report showing an agent on the target run.
func TestHostMoveNeedsTheSourceHostsOwnReport3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}, terminal: "silent"}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	_, err := runMove(t, srv.URL, "--config", source.config, "--report-timeout", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(platform.writes()) != 0 || len(procs.stopped) != 0 {
		t.Fatalf("err %v writes %v stopped %v", err, platform.writes(), procs.stopped)
	}

	receipt := moveReceipt()
	for _, terminal := range []string{"silent", "idle"} {
		platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true}, live: true, terminal: terminal, held: true, heldReason: backHoldReason("orca1", "s1")}
		srv := platform.serve(t)
		target := newMoveMachine(t)
		target.registered(t, "m1")
		procs := seamMove(t, target.tree, stepIdle)
		procs.agents = 0
		_, err := runMove(t, srv.URL, "--config", target.config, "--receipt", receipt, "--report-timeout", "20ms", "--yes")
		if exitcode.FromError(err) != exitcode.Conflict || len(procs.launched) != 0 || len(platform.writes()) != 0 {
			t.Fatalf("%s: err %v launched %d", terminal, err, len(procs.launched))
		}
	}
}

// One idle read is not proof: an agent that is idle once and busy on the next
// read is never stopped.
func TestHostMoveNeedsTwoIdleReads3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	idle, busy := &fakeOrcaRunner{tree: source.tree, screen: stepIdle}, &fakeOrcaRunner{tree: source.tree, screen: stepBusy}
	var mu sync.Mutex
	reads := 0
	orcaRunner = func(string) orcaterm.Runner {
		return func(ctx context.Context, argv []string) orcaterm.Result {
			mu.Lock()
			defer mu.Unlock()
			if strings.Join(argv[:2], " ") == "terminal read" {
				if reads++; reads%2 == 0 {
					return busy.run(ctx, argv)
				}
			}
			return idle.run(ctx, argv)
		}
	}
	_, err := runMove(t, srv.URL, "--config", source.config, "--idle-timeout", "50ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || len(procs.stopped) != 0 {
		t.Fatalf("err %v stopped %v after %d reads", err, procs.stopped, reads)
	}
}

// An idle screen says nothing about a process that does not run in that
// terminal, so such a process is never stopped on its evidence.
func TestHostMoveNeverStopsAProcessOutsideTheIdleTerminals3784(t *testing.T) {
	for name, handle := range map[string]string{"no terminal": "", "another terminal": "term_other"} {
		platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
		srv := platform.serve(t)
		source := newMoveMachine(t)
		source.bind(t)
		procs := seamMove(t, source.tree, stepIdle)
		hostMoveOwners = func(context.Context, string) ([]hostpoller.AgentTerminal, error) {
			return []hostpoller.AgentTerminal{{PID: 7, Handle: "term_iris"}, {PID: 8, Handle: handle}}, nil
		}
		_, err := runMove(t, srv.URL, "--config", source.config, "--idle-timeout", "20ms", "--yes")
		if exitcode.FromError(err) != exitcode.Conflict || len(procs.stopped) != 0 {
			t.Fatalf("%s: err %v stopped %v", name, err, procs.stopped)
		}
	}
}

// `--workdir="$VAR"` with VAR unset is not the same as leaving --workdir out.
func TestHostMoveRefusesAnEmptyFlag3784(t *testing.T) {
	for _, flag := range []string{"--workdir", "--from-workdir", "--repo", "--branch", "--base-branch", "--receipt-out"} {
		platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
		srv := platform.serve(t)
		source := newMoveMachine(t)
		source.bind(t)
		procs := seamMove(t, source.tree, stepIdle)
		_, err := runMove(t, srv.URL, "--config", source.config, flag+"= ", "--yes")
		if exitcode.FromError(err) != exitcode.Usage || !strings.Contains(err.Error(), flag+" was given empty") || platform.log() != "" || len(procs.stopped) != 0 {
			t.Fatalf("%s: err %v log %q", flag, err, platform.log())
		}
	}
}

// A launched agent that never binds is still on record for a --json caller.
func TestHostMovePrintsTheLaunchBeforeABindTimeout3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true, "m1": true}, live: true, held: true, heldReason: backHoldReason("orca1", "s1")}
	srv := platform.serve(t)
	target := newMoveMachine(t)
	target.registered(t, "m1")
	procs := seamMove(t, target.tree, stepIdle)
	procs.agents = 0
	receipt := moveReceipt()
	out, err := runMove(t, srv.URL, "--config", target.config, "--receipt", receipt, "--bind-timeout", "20ms", "--yes")
	if exitcode.FromError(err) != exitcode.Conflict || !strings.Contains(out, `"launched": true`) || !strings.Contains(out, `"sessionId": "s1"`) {
		t.Fatalf("err %v out %s", err, out)
	}
}

// A person who answers no leaves the platform and the agent as they were, and
// is asked only about a move that passed its checks.
func TestHostMoveAnsweredNoChangesNothing3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	streams, out, errOut := output.TestTTY("n\n")
	_, err := runMoveWith(t, streams, out, srv.URL, "--config", source.config)
	if exitcode.FromError(err) != exitcode.Cancelled || len(platform.writes()) != 0 || len(procs.stopped) != 0 {
		t.Fatalf("err %v writes %v stopped %v", err, platform.writes(), procs.stopped)
	}
	if !strings.Contains(errOut.String(), "hold it leave-alone here and stop its agent") || !strings.Contains(platform.log(), "HostRegistrationsPage") {
		t.Fatalf("prompt %q log %q", errOut.String(), platform.log())
	}
}

// The census that proves the agent is gone is Linux-only.
func TestHostMoveRefusesOffLinux3784(t *testing.T) {
	platform := &movePlatform{source: "SERVER", assigned: map[string]bool{"orca1": true}, live: true, trees: []string{"repo/iris"}}
	srv := platform.serve(t)
	source := newMoveMachine(t)
	source.bind(t)
	procs := seamMove(t, source.tree, stepIdle)
	hostMovePlatform = "darwin"
	_, err := runMove(t, srv.URL, "--config", source.config, "--yes")
	if exitcode.FromError(err) != exitcode.Usage || !strings.Contains(err.Error(), "needs Linux") || platform.log() != "" || len(procs.stopped) != 0 {
		t.Fatalf("err %v log %q stopped %v", err, platform.log(), procs.stopped)
	}
}

func TestCallerRunsInSeesItsOwnWorkingDirectory3784(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("needs /proc")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if in, err := callerRunsIn(wd); err != nil || !in {
		t.Fatalf("in = %v, %v", in, err)
	}
	if in, err := callerRunsIn(t.TempDir()); err != nil || in {
		t.Fatalf("in = %v, %v", in, err)
	}
}

// Moving back onto a host-file machine finds the binding the earlier move left:
// the target run replaces it, once the source's report is accepted.
func TestHostMoveBackOntoAHostFileHostReplacesTheStaleBinding3903(t *testing.T) {
	url, target, procs := onTarget(t, takeoverPlatform())
	target.bind(t)
	if _, err := runMove(t, url, "--config", target.config, "--receipt", moveReceipt(), "--yes"); err != nil || len(procs.launched) != 1 {
		t.Fatalf("launched %d, err %v", len(procs.launched), err)
	}
}
