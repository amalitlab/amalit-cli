package api

import (
	"testing"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// hadron-cli#4045: with no path there is no field to be "at or under", so nothing is tolerated.
// Without the guard every envelope qualifies, including an error attached to no field at all.
func TestIsErrorOnlyAtOrUnderRefusesAnEmptyPath4045(t *testing.T) {
	for name, err := range map[string]error{
		"an error with a path": gqlerror.List{{Message: "x", Path: ast.Path{ast.PathName("memory")}}},
		"an error with none":   gqlerror.List{{Message: "x"}},
	} {
		if IsErrorOnlyAtOrUnder(err) {
			t.Errorf("%s: an empty path must match nothing", name)
		}
	}
}
