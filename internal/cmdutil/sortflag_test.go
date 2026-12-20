package cmdutil

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func TestParseSortFlag(t *testing.T) {
	allowed := []string{"createdAt", "type"}
	keys, err := ParseSortFlag([]string{"type:desc, createdAt", "type"}, allowed)
	if err != nil || len(keys) != 3 || keys[0].Field != "type" || *keys[0].Direction != "desc" || keys[1].Field != "createdAt" || keys[1].Direction != nil || keys[2].Field != "type" {
		t.Fatalf("keys %+v err %v", keys, err) // a repeated field is the server's to refuse
	}
	if keys, err := ParseSortFlag(nil, allowed); keys != nil || err != nil {
		t.Errorf("no value must give no sort: %v %v", keys, err)
	}
	for _, bad := range []string{"model", "Type", "type:up", "type:", "", "type,,createdAt", ":desc"} {
		if _, err := ParseSortFlag([]string{bad}, allowed); err == nil {
			// "" alone is an empty key too
			t.Errorf("%q must be refused", bad)
		} else if got := exitcode.FromError(err); got != exitcode.Usage {
			t.Errorf("%q: exit %d", bad, got)
		}
	}
}
