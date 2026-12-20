package guardedpush

import (
	"context"
	"testing"
)

// cli#3897: the screen is judged on the last read before any key, so a footer
// that stops proving empty during the draft wait holds the draft.
func TestScreenTurningUnprovableDuringTheDraftWaitHolds3897(t *testing.T) {
	f, e := harness()
	f.frame.Draft, f.frame.Empty = "draft", false
	f.observe = func(f *fake) {
		// Reads 1 and 2 are the identity and first waiting reads.
		if f.reads > 2 {
			f.frame.EmptyProvable = false
		}
	}
	r := run(e)
	if r.Outcome != HeldUnknown || r.Phase != "preflight" || r.Reason != "empty-unprovable" || len(f.clears) != 0 || len(f.sends) != 0 {
		t.Errorf("result %+v, %d clears, %d sends; want held empty-unprovable and no key", r, len(f.clears), len(f.sends))
	}
}

// armed marks the last read before any key: the engine claims delivery just
// before it, so the read after the claim is the one the guard must judge.
func armedOnClaim(e *Engine, armed *bool) {
	e.Claim = func(context.Context) error { *armed = true; return nil }
}

func TestOnlyTheLastReadBeforeAKeyIsUnprovableHolds3897(t *testing.T) {
	f, e := harness()
	f.frame.Draft, f.frame.Empty = "draft", false
	armed := false
	armedOnClaim(e, &armed)
	f.observe = func(f *fake) { f.frame.EmptyProvable = !armed }
	r := run(e)
	if r.Outcome != HeldUnknown || r.Phase != "preflight" || r.Reason != "empty-unprovable" || len(f.clears) != 0 || len(f.sends) != 0 {
		t.Errorf("result %+v, %d clears, %d sends; want held empty-unprovable and no key", r, len(f.clears), len(f.sends))
	}
}

func TestFooterRecoveringByTheLastReadBeforeAKeyProceeds3897(t *testing.T) {
	f, e := harness()
	f.frame.Draft, f.frame.Empty = "draft", false
	armed := false
	armedOnClaim(e, &armed)
	f.observe = func(f *fake) {
		// Unprovable through the whole draft wait, provable again on the last read.
		f.frame.EmptyProvable = armed
	}
	r := run(e)
	if r.Outcome != SentWithDraft || len(f.clears) != 1 || f.clears[0] != "draft" || len(f.sends) != 1 {
		t.Errorf("result %+v, clears %q, %d sends; want sent-with-draft after one clear", r, f.clears, len(f.sends))
	}
}
