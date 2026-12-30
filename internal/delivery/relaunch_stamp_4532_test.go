package delivery

import "testing"

// cli#4532 W8: a checkpoint written for a Worker of the main Agent sits under workers:<id>: in the App's shared memory.
func TestValidCheckpointURNAcceptsTheWorkersPrefixAndNothingElse4532(t *testing.T) {
	const base = "hrn:node:acme.com:eng-team-shared:"
	for in, want := range map[string]bool{
		base + "checkpoints:2026-12-30-120000":                                    true,
		base + "workers:cw0123456789abcdef01234567:checkpoints:2026-12-30-120000": true,
		base + "workers:w1:checkpoints:2026-12-30-120000":                         true,
		base + "workers:../x:checkpoints:2026-12-30-120000":                       false,
		base + "workers::checkpoints:2026-12-30-120000":                           false,
		base + "workers:w1:x:checkpoints:2026-12-30-120000":                       false,
		base + "notes:checkpoints:2026-12-30-120000":                              false,
		base + "workers:w1:sheds:2026-12-30-120000":                               false,
	} {
		if got := ValidCheckpointURN(in); got != want {
			t.Errorf("ValidCheckpointURN(%q) = %v, want %v", in, got, want)
		}
	}
}
