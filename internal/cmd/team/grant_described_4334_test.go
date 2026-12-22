package team

import "testing"

// amalit-cli#4334: the values cell is found by position, and the position is pinned to the name.
func TestGrantValuesIndexNamesTheValuesField4334(t *testing.T) {
	if workerGrantNames[workerGrantValuesAt] != "values" {
		t.Errorf("workerGrantValuesAt %d is %q", workerGrantValuesAt, workerGrantNames[workerGrantValuesAt])
	}
	if managerGrantNames[managerGrantValuesAt] != "values" {
		t.Errorf("managerGrantValuesAt %d is %q", managerGrantValuesAt, managerGrantNames[managerGrantValuesAt])
	}
}
