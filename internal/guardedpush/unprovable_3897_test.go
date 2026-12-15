package guardedpush

import "testing"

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
