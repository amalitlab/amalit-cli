package cmdutil

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// #4133: urn-lib-go (taken in #4131) refuses a node ref carrying two `@<host>`
// suffixes at its qualification gate. This pins only THAT the CLI refuses one
// as a usage error, so a later library bump that reopens it fails here. It
// deliberately asserts neither a reason nor a ParseCause: the library does not
// promise one for a stacked suffix (cor:urn:010:02).
//
// The bare-secret federated-suffix case from the issue is not pinned here:
// `secret get|set|update|rm` forward an hrn:secret: ref to the server with no
// local grammar check (cli#1994), so there is no client-side refusal to pin, and
// BatchNodeRef/ResolveNodeURN/CanonicalNodeURN refuse any hrn:secret: ref as the
// wrong kind, so such a case would pass whatever the library does with the suffix.
func TestNodeRefRefusesStackedHostSuffix4133(t *testing.T) {
	const bare = "acme.com::mm::a"            // scheme-less base
	const prefixed = "hrn:node:acme.com:mm:a" // prefixed base
	usage := func(t *testing.T, what string, got string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s = %q, want a usage error", what, got)
		}
		if code := exitcode.FromError(err); code != exitcode.Usage {
			t.Errorf("%s: exit code = %d, want %d (usage)", what, code, exitcode.Usage)
		}
	}

	// Controls first: each base without a suffix is accepted by the functions
	// below, so the suffix is the only variable in the refusals that follow.
	t.Run("controls", func(t *testing.T) {
		for _, ref := range []string{bare, prefixed} {
			if _, err := BatchNodeRef("", ref); err != nil {
				t.Errorf("BatchNodeRef(%q) control: %v", ref, err)
			}
			if _, err := CanonicalNodeURN(ref); err != nil {
				t.Errorf("CanonicalNodeURN(%q) control: %v", ref, err)
			}
		}
	})

	refused := []struct{ name, ref string }{
		{"scheme-less, two host suffixes", bare + "@x.com@y.com"},
		{"prefixed, two host suffixes", prefixed + "@x.com@y.com"},
		{"prefixed, three host suffixes", prefixed + "@x.com@y.com@z.com"},
	}
	for _, tt := range refused {
		t.Run("BatchNodeRef/"+tt.name, func(t *testing.T) {
			got, err := BatchNodeRef("", tt.ref)
			usage(t, "BatchNodeRef("+tt.ref+")", got, err)
		})
		// CanonicalNodeURN (the headless entry-node surface) is the no-network
		// gate for the prefixed spelling too.
		t.Run("CanonicalNodeURN/"+tt.name, func(t *testing.T) {
			got, err := CanonicalNodeURN(tt.ref)
			usage(t, "CanonicalNodeURN("+tt.ref+")", got, err)
		})
	}

	// ResolveNodeURN refuses a scheme-less ref client-side, before any call, so
	// no command or client is needed (a nil dereference would fail this test
	// loudly). A prefixed ref goes to the server there, so a library bump on that
	// path is caught by the server, not here; CanonicalNodeURN pins the prefixed
	// gate instead. Mutating the scheme-less gate makes this subtest fail.
	t.Run("ResolveNodeURN/scheme-less, two host suffixes", func(t *testing.T) {
		ref := bare + "@x.com@y.com"
		got, err := ResolveNodeURN(nil, nil, ref)
		usage(t, "ResolveNodeURN("+ref+")", got, err)
	})
}
