package team

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
	"github.com/amalitlab/amalit-cli/v2/internal/testplatform"
)

// cli#3822: a delivery line that `team push` erases and that does not reach the
// agent stays due. One fake terminal serves the poller's deliverer and the real
// push command.

const heldLine3822 = "[hadron chat #5] Ada: dispatch"

type composer3822 struct {
	draft     string
	busy      bool
	submitted string // what a push got to the agent
	mode      string
	sends     []string
	entered   bool   // the submit has been made
	unclaimed bool   // no lock can be made in the worktree
	footer    string // replaces the captured frame's footer row (cli#3897)
}

func (c *composer3822) tail() []string {
	lines := pushIdle("claude")
	if c.footer != "" {
		lines[len(lines)-1] = c.footer
	}
	if c.busy {
		lines = append([]string{"Claude Code v2.1.303", c.submitted, "Working (1s)"}, lines[len(lines)-4:]...)
	}
	return lines
}

// poller3822 is the deliverer's side of the fake terminal.
type poller3822 struct {
	c        *composer3822
	worktree string
	receipt  orcaterm.Receipt
	typed    []string
}

func (p *poller3822) List(context.Context) ([]orcaterm.Terminal, error) {
	identity := "claude"
	return []orcaterm.Terminal{{Handle: "terminal", WorktreePath: p.worktree, AgentIdentity: &identity, Connected: true, Writable: true}}, nil
}
func (p *poller3822) ReadScreen(context.Context, string) *orcaterm.Screen {
	return &orcaterm.Screen{Source: "screen", Tail: p.c.tail(), Draft: p.c.draft}
}
func (p *poller3822) Send(_ context.Context, _, text string, o orcaterm.SendOptions) orcaterm.Receipt {
	p.typed = append(p.typed, text)
	switch {
	case o.NoEnter:
		p.c.draft = ""
	case p.receipt.TurnStarted:
		p.c.draft = ""
	default:
		p.c.draft = text // accepted, not submitted
	}
	return p.receipt
}

type server3822 struct{ acks int }

func (s *server3822) Ack(context.Context, string, []delivery.Through) (delivery.AckResult, error) {
	s.acks++
	return delivery.Acked, nil
}
func (s *server3822) Hold(context.Context, string, string, string) error { return nil }

type rig3822 struct {
	t        *testing.T
	c        *composer3822
	worktree string
	state    string
	server   *server3822
	api      string
}

func newRig3822(t *testing.T) *rig3822 {
	t.Helper()
	t.Setenv("AMALIT_TOKEN", "hdr_user_FAKE")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	testplatform.IsolateUserCache(t)
	senderDir := t.TempDir()
	t.Setenv(GitDirEnv, senderDir)
	target := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", target).CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v", out, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"capabilities":[]}`)
			return
		}
		var q struct {
			OperationName string
			Variables     map[string]any
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("bad query")
		}
		w.Header().Set("Content-Type", "application/json")
		switch q.OperationName {
		case "GetBoundSessionLiveness":
			_, _ = fmt.Fprintf(w, `{"data":{"session":{"id":%q,"endedAt":null,"isLive":true}}}`, q.Variables["id"])
		case "GetTeamSession":
			worker := "recipient"
			if q.Variables["id"] == "sender-session" {
				worker = "sender"
			}
			_, _ = fmt.Fprintf(w, `{"data":{"session":{"id":%q,"workerId":%q,"tool":"claude-code","endedAt":null}}}`, q.Variables["id"], worker)
		case "GetWorker":
			id := "recipient"
			if q.Variables["ref"] == "sender" {
				id = "sender"
			}
			_, _ = fmt.Fprintf(w, `{"data":{"worker":{"id":%q,"appId":"app","name":"Iris","displayName":"Iris","retiredAt":null}}}`, id)
		default:
			t.Errorf("unexpected operation %s", q.OperationName)
		}
	}))
	t.Cleanup(srv.Close)
	for path, b := range map[string]binding{
		filepath.Join(senderDir, bindingFileName):      {WorkerID: "sender", SessionID: "sender-session", AppID: "app", Server: srv.URL},
		filepath.Join(target, ".git", bindingFileName): {WorkerID: "recipient", SessionID: "recipient-session", AppID: "app", Server: srv.URL},
	} {
		data, _ := json.Marshal(b)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The engine's waits run on a clock that sleeping advances.
	now := time.Now()
	oldNow, oldSleep, oldRunner := pushNow, pushSleep, pushRunner
	t.Cleanup(func() { pushNow, pushSleep, pushRunner = oldNow, oldSleep, oldRunner })
	pushNow = func() time.Time { return now }
	pushSleep = func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }
	rig := &rig3822{t: t, c: &composer3822{}, worktree: target, state: t.TempDir(), server: &server3822{}, api: srv.URL}
	pushRunner = func() orcaterm.Runner { return rig.orca }
	return rig
}

// orca is the push command's side of the fake terminal.
func (r *rig3822) orca(_ context.Context, args []string) orcaterm.Result {
	c := r.c
	switch args[1] {
	case "list":
		return envelope(map[string]any{"terminals": []any{map[string]any{"handle": "terminal", "worktreePath": r.worktree, "agentIdentity": "claude", "connected": true, "writable": true}}})
	case "read":
		// Something is typed between the claim and the read that follows it.
		if c.mode == "typed-under-claim" {
			if release, err := delivery.ClaimComposer(r.worktree); err != nil {
				c.draft = "typed since"
			} else {
				release()
			}
		}
		// The confirming reads hold no claim: a delivery pass is not kept out
		// for the whole confirmation.
		if c.entered && !c.unclaimed {
			release, err := delivery.ClaimComposer(r.worktree)
			if err != nil {
				r.t.Errorf("the composer is still claimed after the submit: %v", err)
			} else {
				release()
			}
		}
		return envelope(map[string]any{"terminal": map[string]any{"source": "screen", "tail": c.tail(), "draft": c.draft}})
	}
	text, enter := "", false
	for i, a := range args {
		switch a {
		case "--text":
			text = args[i+1]
		case "--enter":
			enter = true
		}
	}
	c.sends = append(c.sends, text)
	// Held from the clear to the submit: no delivery pass can act between.
	if release, err := delivery.ClaimComposer(r.worktree); err == nil {
		release()
		r.t.Error("the composer was not claimed during a send")
	}
	accepted := orcaterm.Result{Stdout: `{"ok":true,"result":{"send":{"accepted":true}}}`}
	if !enter { // the clear
		switch c.mode {
		case "clear-unconfirmed": // it landed, the receipt is lost
			c.draft = ""
			return orcaterm.Result{Code: 1}
		case "clear-lost": // it did not land either
			return orcaterm.Result{Code: 1}
		case "clear-not-empty": // a turn starts right after the clear
			c.draft, c.busy = "", true
		default:
			c.draft = ""
		}
		return accepted
	}
	c.entered = true
	switch c.mode {
	case "send-unconfirmed":
		return orcaterm.Result{Code: 1}
	case "turn-not-confirmed": // taken, no turn seen
		return accepted
	}
	c.submitted, c.busy = text, true
	return accepted
}

func (r *rig3822) batch() delivery.Batch {
	now := time.Now()
	return delivery.Batch{
		ID: "proof", BatchKey: "key-5", WorkerID: "recipient",
		Ranges:       []delivery.Range{{ChannelID: "ch", Incarnation: 1, FromSeq: 5, ThroughSeq: 5, Seqs: []int{5}}},
		Text:         heldLine3822,
		DeliverAfter: now.Add(-time.Minute), BusyDeadline: now.Add(10 * time.Minute),
		ProofExpiresAt: now.Add(15 * time.Minute),
	}
}

// pollerPass is one delivery by a newly started poller over the same state.
func (r *rig3822) pollerPass(receipt orcaterm.Receipt) (delivery.Outcome, []string) {
	r.t.Helper()
	p := &poller3822{c: r.c, worktree: r.worktree, receipt: receipt}
	d := delivery.New(r.server, p, r.state)
	o := d.Deliver(context.Background(), r.batch(), delivery.Recipient{WorkerID: "recipient", Name: "Iris", TUI: "claude", Worktrees: []string{r.worktree}})
	return o, p.typed
}

// strand leaves the batch line typed and not proven submitted.
func (r *rig3822) strand() {
	r.t.Helper()
	o, _ := r.pollerPass(orcaterm.Receipt{Accepted: true, Stages: []string{"input_accepted"}})
	if o.Kind != delivery.Held || r.c.draft != heldLine3822 {
		r.t.Fatalf("setup: outcome %+v draft %q", o, r.c.draft)
	}
}

func (r *rig3822) push(mode string) (int, string) {
	r.t.Helper()
	r.c.mode = mode
	f := cmdutil.NewFactory()
	f.ServerFlag, f.JSON = r.api, true
	streams, out, _ := output.Test()
	f.IOStreams = streams
	cmd := newCmdTeamPush(f)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"hrn:worker:example.com:team:iris", "--text", "hi"})
	err := cmd.Execute()
	if err == nil {
		return 0, out.String()
	}
	return exitcode.FromError(err), out.String()
}

var turnStarted3822 = orcaterm.Receipt{Accepted: true, TurnStarted: true}

func TestAPushThatErasesAHeldLineLeavesItDue(t *testing.T) {
	for mode, reason := range map[string]string{
		"clear-unconfirmed": "clear-unconfirmed",
		"clear-lost":        "clear-unconfirmed",
		"clear-not-empty":   "clear-not-empty",
		"send-unconfirmed":  "send-unconfirmed",
	} {
		t.Run(mode, func(t *testing.T) {
			r := newRig3822(t)
			r.strand()
			code, out := r.push(mode)
			if code != 12 || !strings.Contains(out, reason) {
				t.Fatalf("push: exit %d %s", code, out)
			}
			r.c.busy = false
			o, typed := r.pollerPass(turnStarted3822)
			if len(typed) == 0 || typed[len(typed)-1] != heldLine3822 {
				t.Fatalf("outcome %+v typed %q acks %d: want the erased line sent again", o, typed, r.server.acks)
			}
			if o.Kind != delivery.Delivered || r.server.acks != 1 {
				t.Fatalf("outcome %+v acks %d", o, r.server.acks)
			}
		})
	}
}

// The line reached the agent quoted, or Orca took the input that carried it
// (an unproven typing counts as typed, cor:agt:080:12): acknowledged, not sent
// again.
func TestAPushThatCarriedTheHeldLineCountsItAsTyped(t *testing.T) {
	for mode, want := range map[string]int{"sent-with-draft": 9, "turn-not-confirmed": 12} {
		t.Run(mode, func(t *testing.T) {
			r := newRig3822(t)
			r.strand()
			if code, out := r.push(mode); code != want {
				t.Fatalf("push: exit %d %s", code, out)
			}
			r.c.busy = false
			o, typed := r.pollerPass(turnStarted3822)
			if o.Kind != delivery.Reconciled || len(typed) != 0 || r.server.acks != 1 {
				t.Fatalf("outcome %+v typed %q acks %d", o, typed, r.server.acks)
			}
		})
	}
}

// A push that cannot note the erase sends no key at all.
func TestAPushThatCannotNoteTheEraseSendsNothing(t *testing.T) {
	r := newRig3822(t)
	r.strand()
	gitDir := filepath.Join(r.worktree, ".git")
	if err := os.Chmod(gitDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gitDir, 0o700) })
	if os.WriteFile(filepath.Join(gitDir, "probe"), nil, 0o600) == nil {
		t.Skip("this user writes into a read-only directory")
	}
	code, out := r.push("sent-with-draft")
	if code != 11 || !strings.Contains(out, "draft-clear-not-recorded") || len(r.c.sends) != 0 {
		t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
	}
}

// While a delivery pass holds the composer, a push sends no key.
func TestAPushWaitsOutADeliveryPassAndThenHolds(t *testing.T) {
	r := newRig3822(t)
	r.strand()
	release, err := delivery.ClaimComposer(r.worktree)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	code, out := r.push("sent-with-draft")
	if code != 10 || !strings.Contains(out, "delivery-busy") || len(r.c.sends) != 0 {
		t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
	}
}

// The claim is not only for the poller's own line: a push onto an empty composer
// or over a person's draft sends input too, and the poller must not type into the
// same composer between push's last read and its send.
func TestEveryPushSendHoldsTheComposerClaim(t *testing.T) {
	for name, c := range map[string]struct {
		draft string
		want  int
	}{
		"empty composer": {draft: "", want: 0},
		"person's draft": {draft: "half a thought", want: 9},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig3822(t)
			r.c.draft = c.draft
			// The fake's sends fail the test if the composer is not claimed.
			if code, out := r.push(""); code != c.want || len(r.c.sends) == 0 {
				t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
			}
		})
		t.Run(name+", a delivery pass has it", func(t *testing.T) {
			r := newRig3822(t)
			r.c.draft = c.draft
			release, err := delivery.ClaimComposer(r.worktree)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if code, out := r.push(""); code != 10 || !strings.Contains(out, "delivery-busy") || len(r.c.sends) != 0 {
				t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
			}
		})
	}
}

// Where push cannot make the lock, a push that has nothing to note goes on
// without it rather than hold for good.
func TestAPushGoesOnWhereNoComposerLockCanBeMade(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write to")
	}
	for name, c := range map[string]struct {
		draft string
		want  int
	}{
		"empty composer": {draft: "", want: 0},
		"person's draft": {draft: "half a thought", want: 9},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig3822(t)
			r.c.draft = c.draft
			r.c.unclaimed = true
			dir := filepath.Join(r.worktree, ".git")
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			if code, out := r.push(""); code != c.want || len(r.c.sends) == 0 {
				t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
			}
		})
	}
}

// However a push ends once it holds the claim, the claim is given back: a lock
// left held would keep the poller off that composer while this process lives.
func TestAPushThatStopsUnderTheClaimGivesItBack(t *testing.T) {
	for mode, c := range map[string]struct {
		draft  string
		want   int
		reason string
	}{
		"typed-under-claim":  {want: 11, reason: "pre-send-changed"},
		"clear-unconfirmed":  {draft: "half a thought", want: 12, reason: "clear-unconfirmed"},
		"clear-not-empty":    {draft: "half a thought", want: 12, reason: "clear-not-empty"},
		"send-unconfirmed":   {want: 12, reason: "send-unconfirmed"},
		"turn-not-confirmed": {want: 12, reason: "turn-not-confirmed"},
	} {
		t.Run(mode, func(t *testing.T) {
			r := newRig3822(t)
			r.c.draft = c.draft
			if code, out := r.push(mode); code != c.want || !strings.Contains(out, c.reason) {
				t.Fatalf("push: exit %d sends %q %s", code, r.c.sends, out)
			}
			release, err := delivery.ClaimComposer(r.worktree)
			if err != nil {
				t.Fatalf("the composer is still claimed after the push: %v", err)
			}
			release()
		})
	}
}
