package delivery

import "testing"

// cli#3944: an EVENT wake's line names the event type and the task's handle,
// and shows a title only when the server sends one.
func TestTheEventWakeLine3944(t *testing.T) {
	task := &TaskReason{Event: "task.finished", ID: "i1", Handle: "AT9"}
	if got, want := renderTask(task), TaskPrefix+" task.finished (AT9, i1)"; got != want {
		t.Errorf("no title: %q, want %q", got, want)
	}
	task.Title = "Build"
	if got, want := renderTask(task), TaskPrefix+" task.finished: Build (AT9, i1)"; got != want {
		t.Errorf("title: %q, want %q", got, want)
	}
}
