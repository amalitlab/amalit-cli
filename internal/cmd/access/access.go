// Package access implements `amalit access` — inspecting who can do what.
// `check <user> <resource>` is the client side of
// hadron-server's authoritative effectiveAccess resolver (#323): it answers
// "what access does this user have to this resource?" without re-deriving the
// server's authorization rules.
package access

import (
	urnlib "github.com/amalitlab/urn-lib-go"
	"strings"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// NewCmdAccess builds the `access` command group.
func NewCmdAccess(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access <command>",
		Short: "Inspect access permissions",
		Long: `See what a user can do with resources and why. amalit access check asks
the server for one user's effective access (read, write, manage, delete) to one
resource and lists the grants that confer it. amalit access audit asks the same
for up to 200 resources at once, for you or another user.`,
		Example: `  amalit access check alice@acme.com hrn:mem:acme.com:kb
  amalit access audit hrn:mem:acme.com:kb hrn:app:acme.com:support`,
	}
	cmd.AddCommand(newCmdCheck(f))
	cmd.AddCommand(newCmdAudit(f))
	return cmd
}

// normalizeResourceRef shapes a resource reference into what
// effectiveAccess(resource:) expects: a fully-qualified hrn:<type>: URN for a
// memory/node/app/agent, or a bare id for an AiServiceConfig (the one URN-less
// kind). A scheme-prefixed ref passes through verbatim — the server dispatches
// on its type. An unprefixed ref containing ":" is an under-qualified shorthand
// (e.g. acme.com::kb): the server would misread it as a config id, so reject it
// with guidance instead.
func normalizeResourceRef(ref string) (string, error) {
	r := strings.TrimSpace(ref)
	if r == "" {
		return "", exitcode.Newf(exitcode.Usage, "empty resource reference")
	}
	if urnlib.HasSchemePrefix(r) {
		return r, nil
	}
	if strings.Contains(r, ":") {
		return "", exitcode.Newf(exitcode.Usage,
			"the resource reference is not a fully-qualified URN (the value given is not shown) — prefix it with its kind "+
				"(hrn:mem:, hrn:node:, hrn:app:, or hrn:agent:; the legacy hrn:memory: "+
				"is also accepted), e.g. hrn:mem:<root>:<slug>; "+
				"a bare, colon-free id is read as an AiServiceConfig id")
	}
	return r, nil
}
