package macterm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

type fakeOrca struct {
	terms []orcaterm.Terminal
	err   error
	sent  []string
}

func (o *fakeOrca) List(context.Context) ([]orcaterm.Terminal, error) { return o.terms, o.err }
func (o *fakeOrca) ReadScreen(_ context.Context, h string) *orcaterm.Screen {
	return &orcaterm.Screen{Source: orcaterm.SourceScreen, Tail: []string{"orca " + h}}
}
func (o *fakeOrca) Send(_ context.Context, h, text string, _ orcaterm.SendOptions) orcaterm.Receipt {
	o.sent = append(o.sent, h+"|"+text)
	return orcaterm.Receipt{Accepted: true, Class: orcaterm.ReplyAccepted}
}

func TestUnionRoutesByHandleAndKeepsOrcaWhole4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n", write: "wrote|1\n", read: "1|-\n" + idleScreen}
	orca := &fakeOrca{terms: []orcaterm.Terminal{{Handle: "term_1", Connected: true}}}
	u := &Union{Orca: orca, Ports: []*Port{newPort(Terminal, m)}}
	terms, err := u.List(context.Background())
	if err != nil || len(terms) != 2 || terms[0].Handle != "term_1" || !strings.HasPrefix(terms[1].Handle, HandlePrefix) {
		t.Fatalf("%+v %v", terms, err)
	}
	mh := terms[1].Handle
	if r := u.Send(context.Background(), mh, "wake", orcaterm.SendOptions{}); !r.Accepted || m.writes() != 1 || len(orca.sent) != 0 {
		t.Fatalf("a mac handle goes to its port only: %+v writes=%d orca=%v", r, m.writes(), orca.sent)
	}
	if r := u.Send(context.Background(), "term_1", "wake", orcaterm.SendOptions{}); !r.Accepted || m.writes() != 1 || len(orca.sent) != 1 {
		t.Fatalf("an Orca handle goes to Orca only: %+v", r)
	}
	if sc := u.ReadScreen(context.Background(), "term_1"); sc == nil || sc.Tail[0] != "orca term_1" {
		t.Fatalf("%+v", sc)
	}
	if sc := u.ReadScreen(context.Background(), mh); sc == nil || len(sc.Tail) == 0 || strings.HasPrefix(sc.Tail[0], "orca") {
		t.Fatalf("%+v", sc)
	}
	// A handle of an app this union has no port for is never sent to Orca.
	if r := u.Send(context.Background(), Handle{App: ITerm2, TTY: "/dev/ttys005", PID: 80}.String(), "x", orcaterm.SendOptions{}); r.Accepted || len(orca.sent) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestUnionWithoutOrcaListsTheTerminalAppsAndSaysNothingElse4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n"}
	u := &Union{Orca: &fakeOrca{err: errors.New("orca not running")}, Ports: []*Port{newPort(Terminal, m)}}
	terms, err := u.List(context.Background())
	if err != nil || len(terms) != 1 {
		t.Fatalf("Orca absent is the normal case on a plain Mac: %+v %v", terms, err)
	}
	m.tabs = "/dev/ttys099|-\n" // no agent tab
	if _, err := u.List(context.Background()); err == nil {
		t.Fatal("Orca's error is returned when nothing else is listed")
	}
	// An Orca that is installed but closed does not stop the terminal apps' agents from being listed; the host is told.
	m.tabs = "/dev/ttys005|-\n"
	var failed []App
	u.OnFail = func(a App, _ error) { failed = append(failed, a) }
	if terms, err := u.List(context.Background()); err != nil || len(terms) != 1 || len(failed) != 1 || failed[0] != "Orca" {
		t.Fatalf("partial list with Orca marked unanswered: %+v %v %v", terms, err, failed)
	}
	// An app that holds none of our agents is never asked for its tabs.
	m.calls = nil
	u.Ports[0].Census = fakeCensus{procs: []Proc{{PID: 70, PPID: 1, Command: appExe(Terminal)}}}
	if _, _ = u.List(context.Background()); len(m.calls) != 0 {
		t.Fatalf("no agent of ours in the app, so no Apple Event: %v", m.calls)
	}
}

func TestUnionMissingGrantListsNothingFromThatAppAndSaysSo4431(t *testing.T) {
	m := &fakeMac{result: func([]string) (Result, bool) { return Result{Code: 1, Stderr: grantErr}, true }}
	var told []App
	u := &Union{Orca: &fakeOrca{terms: []orcaterm.Terminal{{Handle: "term_1"}}}, Ports: []*Port{newPort(Terminal, m)}, OnApp: func(a App, missing bool) {
		if missing {
			told = append(told, a)
		}
	}}
	terms, err := u.List(context.Background())
	if err != nil || len(terms) != 1 || len(told) != 1 || told[0] != Terminal {
		t.Fatalf("%+v %v %v", terms, err, told)
	}
	if m.writes() != 0 {
		t.Fatal("nothing is written")
	}
}

func TestANotRunningAppIsNeverStartedByARead4431(t *testing.T) {
	for _, app := range Apps {
		for name, argv := range map[string][]string{"list": listScript(app), "read": readScript(app, "/dev/ttys005"), "write": writeScript(app, "/dev/ttys005", "x", true)} {
			src := strings.Join(argv, "\n")
			guard := strings.Index(src, `is running`)
			tell := strings.Index(src, `tell application`)
			if guard < 0 || tell < 0 || guard > tell {
				t.Errorf("%s %s: the running check comes before the first tell", app, name)
			}
		}
	}
	m := &fakeMac{result: func([]string) (Result, bool) {
		return Result{Code: 1, Stderr: "execution error: not running (-600)"}, true
	}}
	p := newPort(Terminal, m)
	if terms, err := p.List(context.Background()); err != nil || len(terms) != 0 {
		t.Fatalf("a closed app has no terminals and no error: %+v %v", terms, err)
	}
	if err := p.CheckGrant(context.Background()); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("%v", err)
	}
}

// An app that holds none of our agents is not asked, and a grant warning recorded for it is neither set nor cleared by
// a list that never asked: OnApp is not called for it.
func TestUnionLeavesAnAppWithNoAgentOfOursAlone4431(t *testing.T) {
	m := &fakeMac{tabs: "/dev/ttys005|-\n"}
	p := newPort(Terminal, m)
	p.Census = fakeCensus{procs: []Proc{{PID: 70, PPID: 1, Command: appExe(Terminal)}}}
	var told int
	u := &Union{Orca: &fakeOrca{}, Ports: []*Port{p}, OnApp: func(App, bool) { told++ }}
	if _, err := u.List(context.Background()); err != nil || told != 0 || len(m.calls) != 0 {
		t.Fatalf("told=%d calls=%d err=%v", told, len(m.calls), err)
	}
}

// An app whose list fails for a reason other than the grant is reported, not dropped: its agents are missing from the list.
func TestUnionReportsAnAppWhoseListFailed4431(t *testing.T) {
	m := &fakeMac{result: func([]string) (Result, bool) { return Result{Code: 1, Stderr: "execution error: boom (-2700)"}, true }}
	var failed []App
	u := &Union{Orca: &fakeOrca{}, Ports: []*Port{newPort(Terminal, m)}, OnFail: func(a App, _ error) { failed = append(failed, a) }}
	if _, err := u.List(context.Background()); err != nil || len(failed) != 1 || failed[0] != Terminal {
		t.Fatalf("%v %v", failed, err)
	}
}

// The whole matrix of what a list can meet, in one place (Orca answering, failing; the terminal app closed, open with none of
// our agents, open with one; the grant given, missing, the script failing), each with what is listed, told and asked. A
// case nobody thought of is a row to add here, not a fifth review round.
func TestUnionListMatrix4431(t *testing.T) {
	type state int
	const (
		closed state = iota
		noAgent
		withAgent
	)
	type grant int
	const (
		granted grant = iota
		missing
		broken
	)
	procs := map[state][]Proc{
		closed:    {{PID: 80, PPID: 1, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: true}},
		noAgent:   {{PID: 70, PPID: 1, Command: appExe(Terminal)}},
		withAgent: {{PID: 70, PPID: 1, Command: appExe(Terminal)}, {PID: 80, PPID: 70, TTY: "/dev/ttys005", Command: "/u/claude", Foreground: true}},
	}
	names := map[state]string{closed: "app closed", noAgent: "open, none of our agents", withAgent: "open with our agent"}
	gnames := map[grant]string{granted: "granted", missing: "grant missing", broken: "script fails"}
	for _, orcaFails := range []bool{false, true} {
		for _, st := range []state{closed, noAgent, withAgent} {
			for _, g := range []grant{granted, missing, broken} {
				name := fmt.Sprintf("orca fails=%v/%s/%s", orcaFails, names[st], gnames[g])
				t.Run(name, func(t *testing.T) {
					m := &fakeMac{tabs: "/dev/ttys005|-\n"}
					switch g {
					case missing:
						m.result = func([]string) (Result, bool) { return Result{Code: 1, Stderr: grantErr}, true }
					case broken:
						m.result = func([]string) (Result, bool) { return Result{Code: 1, Stderr: "execution error: boom (-2700)"}, true }
					}
					p := newPort(Terminal, m)
					p.Census = fakeCensus{procs: procs[st], agents: []Agent{{PID: 80, TTY: "/dev/ttys005", Family: "claude", Cwd: "/w", Start: "s"}}}
					orca := &fakeOrca{terms: []orcaterm.Terminal{{Handle: "term_1"}}}
					if orcaFails {
						orca = &fakeOrca{err: errors.New("orca closed")}
					}
					var told []string
					u := &Union{Orca: orca, Ports: []*Port{p},
						OnApp:  func(a App, missing bool) { told = append(told, fmt.Sprintf("app %s missing=%v", a, missing)) },
						OnFail: func(a App, _ error) { told = append(told, "fail "+string(a)) }}
					terms, err := u.List(context.Background())

					asked := st == withAgent // only an app holding one of our agents is sent an Apple Event
					wantCalls := 0
					if asked {
						wantCalls = 1
					}
					if len(m.calls) < wantCalls || (!asked && len(m.calls) != 0) {
						t.Errorf("Apple Events sent: %d, asked=%v", len(m.calls), asked)
					}
					var wantTold []string
					if orcaFails {
						wantTold = append(wantTold, "fail Orca")
					}
					listed := 0
					if asked {
						switch g {
						case granted:
							wantTold = append(wantTold, "app Terminal missing=false")
							listed = 1
						case missing:
							wantTold = append(wantTold, "app Terminal missing=true")
						case broken:
							wantTold = append(wantTold, "fail Terminal")
						}
					}
					if strings.Join(told, ",") != strings.Join(wantTold, ",") {
						t.Errorf("told %v want %v", told, wantTold)
					}
					wantTerms := listed
					if !orcaFails {
						wantTerms++
					}
					// Orca's error is the list's only when nothing else could be listed.
					wantErr := orcaFails && listed == 0
					if (err != nil) != wantErr || (err == nil && len(terms) != wantTerms) {
						t.Errorf("terms=%d err=%v; want terms=%d err=%v", len(terms), err, wantTerms, wantErr)
					}
				})
			}
		}
	}
}
