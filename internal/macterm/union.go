package macterm

import (
	"context"
	"errors"

	"github.com/amalitlab/amalit-cli/v2/internal/orcaterm"
)

// Surface is the terminal surface delivery and the reset use: Orca's client is one, a Port is one, and a Union of the two.
type Surface interface {
	List(ctx context.Context) ([]orcaterm.Terminal, error)
	ReadScreen(ctx context.Context, handle string) *orcaterm.Screen
	Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt
}

// Union is Orca's terminals plus the agent tabs of Terminal.app and iTerm2, so a wake reaches an agent in a plain
// terminal on a Mac by the same checks it applies to an Orca terminal. A handle this package made goes to its port; every
// other goes to Orca. It lists the terminal apps' tabs only when they are running and authorized: a missing grant lists
// nothing from that app (so nothing is typed into it) and is reported once per call to OnGrantMissing.
type Union struct {
	Orca  Surface
	Ports []*Port
	// OnApp is told, for every app it lists, whether the read was refused for lack of the grant (missing true) or
	// answered (false). It is not told of other failures. May be nil.
	OnApp func(app App, missing bool)
	// OrcaOptional says Orca is not installed here, so its failing to answer is the normal case. Otherwise an Orca that
	// does not answer fails the list, as it did before the Mac adapters: a partial list would read as "those workers
	// have no terminal".
	OrcaOptional bool
	// OnFail is told of an app whose list failed for a reason other than the grant (a timeout, a script error): its tabs
	// are missing from the list, and the host says so.
	OnFail func(app App, err error)
}

func (u *Union) port(app App) *Port {
	for _, p := range u.Ports {
		if p.App == app {
			return p
		}
	}
	return nil
}

// List is Orca's list with the terminal apps' agent tabs added. Orca not answering is the normal case on a Mac with no
// Orca: its error is returned only when no terminal app has a terminal either.
func (u *Union) List(ctx context.Context) ([]orcaterm.Terminal, error) {
	terms, oerr := u.Orca.List(ctx)
	if oerr != nil {
		if !u.OrcaOptional {
			return nil, oerr
		}
		terms = nil
	}
	added := false
	for _, p := range u.Ports {
		if !p.Hosts(ctx) {
			continue // no agent of ours in this app: it is not asked, and a grant warning for it is not cleared
		}
		more, err := p.List(ctx)
		switch {
		case errors.Is(err, ErrGrantMissing):
			if u.OnApp != nil {
				u.OnApp(p.App, true)
			}
		case err != nil:
			if u.OnFail != nil {
				u.OnFail(p.App, err)
			}
		default:
			if u.OnApp != nil {
				u.OnApp(p.App, false)
			}
			added = added || len(more) > 0
			terms = append(terms, more...)
		}
	}
	if oerr != nil && !added {
		return nil, oerr
	}
	return terms, nil
}

func (u *Union) ReadScreen(ctx context.Context, handle string) *orcaterm.Screen {
	if h, ok := ParseHandle(handle); ok {
		if p := u.port(h.App); p != nil {
			return p.ReadScreen(ctx, handle)
		}
		return nil
	}
	return u.Orca.ReadScreen(ctx, handle)
}

func (u *Union) Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt {
	if h, ok := ParseHandle(handle); ok {
		if p := u.port(h.App); p != nil {
			return p.Send(ctx, handle, text, o)
		}
		return orcaterm.Receipt{Class: orcaterm.ReplyRefused, ErrCode: "UNSUPPORTED"}
	}
	return u.Orca.Send(ctx, handle, text, o)
}
