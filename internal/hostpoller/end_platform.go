package hostpoller

import (
	"context"

	"github.com/hadron-memory/hadron-cli/internal/orcaterm"
)

// EndTerminals is the Orca terminal client the built-in end prompt types through (hadron-cli#3948);
// *orcaterm.Client is one.
type EndTerminals interface {
	List(ctx context.Context) ([]orcaterm.Terminal, error)
	ReadScreen(ctx context.Context, handle string) *orcaterm.Screen
	Send(ctx context.Context, handle, text string, o orcaterm.SendOptions) orcaterm.Receipt
}

// EnableEndPrompt gives a host that runs from the platform the terminal client its worker.end types through.
func (p *Poller) EnableEndPrompt(t EndTerminals) { p.endTerm = t }

// builtinEndPrompt is typed into the terminal of a worker.end on a platform host.
const builtinEndPrompt = ""
