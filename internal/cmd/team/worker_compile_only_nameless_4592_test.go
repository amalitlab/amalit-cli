package team

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4592 item 8: --only names a worker by display name, id or URN. A
// nameless worker's display name is its URN (amalit-server#8876), so it is
// found by its id or its URN, and one that is not in the App is refused.
func TestFilterOnlyNotingFindsANamelessWorker4592(t *testing.T) {
	const urn = "hrn:worker:acme.com:eng-team:wkr2"
	named := batchWorkerRow{Id: "wkr1", DisplayName: "Iris"}
	nameless := batchWorkerRow{Id: "wkr2", DisplayName: urn, Urn: strPtrOf(urn)}
	rows := []batchWorkerRow{nameless, named}
	for _, tc := range []struct {
		only []string
		want []string
	}{
		{[]string{"wkr2"}, []string{"wkr2"}},
		{[]string{urn}, []string{"wkr2"}},
		{[]string{"HRN:WORKER:ACME.COM:ENG-TEAM:WKR2"}, []string{"wkr2"}},
		{[]string{"iris", "wkr2"}, []string{"wkr2", "wkr1"}}, // sorted by display name, lowercased: "hrn:..." < "iris"
		{[]string{"wkr2", urn, "wkr2"}, []string{"wkr2"}},    // one worker named three ways is kept once
	} {
		got, err := filterOnlyNoting(rows, tc.only, "nothing was compiled")
		if err != nil {
			t.Fatalf("%v: %v", tc.only, err)
		}
		ids := []string{}
		for _, w := range got {
			ids = append(ids, w.Id)
		}
		if len(ids) != len(tc.want) {
			t.Fatalf("%v: got %v, want %v", tc.only, ids, tc.want)
		}
		for i := range ids {
			if ids[i] != tc.want[i] {
				t.Fatalf("%v: got %v, want %v", tc.only, ids, tc.want)
			}
		}
	}
	if _, err := filterOnlyNoting(rows, []string{"hrn:worker:acme.com:eng-team:gone"}, "nothing was compiled"); exitcode.FromError(err) != exitcode.NotFound {
		t.Fatalf("a worker not in the App must be NotFound, got %v", err)
	}
}

func strPtrOf(s string) *string { return &s }
