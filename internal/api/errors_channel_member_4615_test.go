package api

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4615 slice B: the refusals joinChannel and leaveChannel raise. Each code has a pin, because a suffix rule
// would otherwise file it somewhere the caller's next step is not (WRITE_REQUIRED rides _REQUIRED into usage,
// 2, though no argument answers it).
func TestMapErrorChannelMembershipRefusals4615(t *testing.T) {
	tests := []struct {
		code string
		want int
	}{
		// Who-may refusals: the caller cannot fix them by rewording.
		{"CHANNEL_MEMBER_WRITE_REQUIRED", exitcode.Forbidden},
		{"CHANNEL_MEMBER_PRIVATE_MEMORY", exitcode.Forbidden},
		{"CHANNEL_MEMBER_WORKER_CANNOT_JOIN", exitcode.Forbidden},
		// An unreadable Channel is not found (the _NOT_FOUND suffix rule).
		{"CHANNEL_NOT_FOUND", exitcode.NotFound},
		// leaveChannel by a non-member.
		{"NOT_CHANNEL_MEMBER", exitcode.NotFound},
		// Retryable: nothing was written, and calling again is safe. 7, as TEAM_READ_BUSY.
		{"CHANNEL_MEMBER_BUSY", exitcode.Unavailable},
		{"CHANNEL_MEMBER_RESTORE_RACE", exitcode.Unavailable},
		// Slice C: updateChannelMember refuses a member ending a pause someone else made. Nothing is written and
		// repeating the same call never helps, so a state conflict (5), not who-may (8) and not retryable (7).
		{"CHANNEL_MEMBER_PAUSED", exitcode.Conflict},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			if got := exitcode.FromError(MapError(gqlErr(tt.code))); got != tt.want {
				t.Errorf("%s: exit %d, want %d", tt.code, got, tt.want)
			}
		})
	}
}
