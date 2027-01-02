package macterm

import (
	"context"
	"errors"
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
