package team

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// collectWorkItemRows copies rows into the shared fragment and refuses a null
// row rather than skipping it (cli#4228, pinned by cli#4274).
func TestCollectWorkItemRows(t *testing.T) {
	type item = gen.TeamWorkItemsByWorkerTeamWorkItemsTeamWorkItemsPageItemsTeamWorkItem
	pick := func(i *item) gen.TeamWorkItemFields { return i.TeamWorkItemFields }
	row := func(id string) *item {
		return &item{TeamWorkItemFields: gen.TeamWorkItemFields{NodeId: id}}
	}
	cases := []struct {
		name    string
		in      []*item
		want    []string
		wantErr bool
	}{
		{"nil page", nil, nil, false},
		{"empty page", []*item{}, nil, false},
		{"rows in order", []*item{row("a"), row("b")}, []string{"a", "b"}, false},
		{"null row first", []*item{nil, row("a")}, nil, true},
		{"null row between rows", []*item{row("a"), nil, row("b")}, nil, true},
		{"only a null row", []*item{nil}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := collectWorkItemRows(tc.in, pick)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("null row accepted, got %d rows", len(got))
				}
				if got != nil {
					t.Errorf("rows returned alongside the refusal: %v", got)
				}
				if code := exitcode.FromError(err); code != exitcode.Error {
					t.Errorf("exit code %d, want %d", code, exitcode.Error)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d rows, want %d", len(got), len(tc.want))
			}
			for i, id := range tc.want {
				if got[i].NodeId != id {
					t.Errorf("row %d is %q, want %q", i, got[i].NodeId, id)
				}
			}
		})
	}
}
