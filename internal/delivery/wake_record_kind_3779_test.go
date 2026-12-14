package delivery

import "testing"

// cli#3779: a record's kind is read from a key in one of WakeReason.Key's
// forms, a prefix, a colon and an identity. Anything else has no kind.
func TestWakeRecordKindNeedsAKeyInOneOfKeysForms(t *testing.T) {
	for key, want := range map[string]WakeKind{
		"tick:tk1:2026-01-02T03:04:05Z": WakeTick,
		"task:ev1:0":                    WakeTask,
		"stop:ev1":                      WakeStop,
		"tick":                          "",
		"task":                          "",
		"stop":                          "",
		"tick:":                         "",
		"task:":                         "",
		"stop:":                         "",
		"mention:ev1":                   "",
		"tasks:ev1":                     "",
		"":                              "",
	} {
		if got := (WakeRecord{Key: key}).Kind(); got != want {
			t.Errorf("Kind of %q = %q, want %q", key, got, want)
		}
	}
}
