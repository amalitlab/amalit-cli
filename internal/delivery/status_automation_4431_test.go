package delivery

import (
	"testing"
	"time"
)

// cli#4431: a terminal app's missing Automation grant is kept in the status snapshot with the time it was first seen,
// survives a poller restart, and is cleared by an answering read.
func TestStatusBookKeepsAMissingAutomationGrant4431(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	b := NewStatusBook(dir)
	b.Automation("Terminal", "-1743", true, t0)
	b.Automation("Terminal", "-1743", true, t0.Add(time.Hour)) // still refused: the first time stays
	if err := b.Step(t0.Add(time.Hour), StepRead); err != nil {
		t.Fatal(err)
	}
	st, err := ReadStatus(dir)
	if err != nil || len(st.Automation) != 1 || !st.Automation["Terminal"].Since.Equal(t0) || st.Automation["Terminal"].Code != "-1743" {
		t.Fatalf("%+v %v", st.Automation, err)
	}
	b2 := NewStatusBook(dir) // a restart
	b2.Automation("iTerm2", "-1743", false, t0)
	if err := b2.Step(t0, StepRead); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadStatus(dir); len(st.Automation) != 1 {
		t.Fatalf("the restart keeps Terminal's and an answering iTerm2 adds nothing: %+v", st.Automation)
	}
	b2.Automation("Terminal", "-1743", false, t0)
	_ = b2.Step(t0, StepRead)
	if st, _ := ReadStatus(dir); len(st.Automation) != 0 {
		t.Fatalf("an answering app clears it: %+v", st.Automation)
	}
}
