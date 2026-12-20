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
	const control = "acme.com::mm::a" // the same ref without a suffix: accepted
	if _, err := BatchNodeRef("", control); err != nil {
		t.Fatalf("control %q must be accepted, got %v", control, err)
	}

	refusedBatch := []struct{ name, ref string }{
		{"scheme-less, two host suffixes", control + "@x.com@y.com"},
		{"prefixed, two host suffixes", "hrn:node:acme.com:mm:a@x.com@y.com"},
	}
	for _, tt := range refusedBatch {
		t.Run("BatchNodeRef/"+tt.name, func(t *testing.T) {
			got, err := BatchNodeRef("", tt.ref)
			if err == nil {
				t.Fatalf("BatchNodeRef(%q) = %q, want a usage error", tt.ref, got)
			}
			if code := exitcode.FromError(err); code != exitcode.Usage {
				t.Errorf("exit code = %d, want %d (usage)", code, exitcode.Usage)
			}
		})
	}

	// CanonicalNodeURN (the headless entry-node surface) is the no-network
	// gate, so it covers both spellings.
	for _, tt := range []struct{ name, ref string }{
		{"scheme-less, two host suffixes", control + "@x.com@y.com"},
		{"prefixed, two host suffixes", "hrn:node:acme.com:mm:a@x.com@y.com"},
		{"prefixed, three host suffixes", "hrn:node:acme.com:mm:a@x.com@y.com@z.com"},
	} {
		t.Run("CanonicalNodeURN/"+tt.name, func(t *testing.T) {
			got, err := CanonicalNodeURN(tt.ref)
			if err == nil {
				t.Fatalf("CanonicalNodeURN(%q) = %q, want a usage error", tt.ref, got)
			}
			if code := exitcode.FromError(err); code != exitcode.Usage {
				t.Errorf("exit code = %d, want %d (usage)", code, exitcode.Usage)
			}
		})
	}
	if _, err := CanonicalNodeURN(control); err != nil {
		t.Fatalf("control %q must be accepted by CanonicalNodeURN, got %v", control, err)
	}

	// ResolveNodeURN refuses a scheme-less ref client-side, before any call, so
	// no command or client is needed. (A prefixed ref goes to the server, so a library bump there is caught by
	// the server, not by this test; CanonicalNodeURN above pins the prefixed gate.)
	t.Run("ResolveNodeURN/scheme-less, two host suffixes", func(t *testing.T) {
		ref := control + "@x.com@y.com"
		got, err := ResolveNodeURN(nil, nil, ref)
		if err == nil {
			t.Fatalf("ResolveNodeURN(%q) = %q, want a usage error", ref, got)
		}
		if code := exitcode.FromError(err); code != exitcode.Usage {
			t.Errorf("exit code = %d, want %d (usage)", code, exitcode.Usage)
		}
	})
}
