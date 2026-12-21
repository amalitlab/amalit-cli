package cmdutil

import (
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gqltypes"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// SortKey is one parsed --sort key: a field the server's enum names and an
// optional direction (nil leaves the server's default, asc).
type SortKey struct {
	Field     string
	Direction *gqltypes.SortDirection
}

// ParseSortFlag parses the values of a repeatable --sort flag (cli#4126,
// cor:api:120:02): each value is a comma-separated list of `field` or
// `field:asc|desc`, and the keys keep the order given. `allowed` is the
// generated schema enum of the field (gen.AllXSortField), so a key the server
// does not define is refused here with the list it does, never guessed.
//
// A repeated field is NOT refused here: the server answers it BAD_USER_INPUT and
// that refusal is shown to the caller as it came. No value yields nil, so the
// caller sends no `sort` at all.
//
// Register the flag with StringArrayVar, not StringSliceVar (cli#4191): a slice
// drops an empty value, so `--sort ""` would arrive here as no value at all.
func ParseSortFlag(values, allowed []string) ([]SortKey, error) {
	var keys []SortKey
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return nil, exitcode.Newf(exitcode.Usage, "--sort: an empty key (the value given is not shown); give field or field:asc|desc")
			}
			field, dir, hasDir := strings.Cut(part, ":")
			if !containsString(allowed, field) {
				return nil, exitcode.Newf(exitcode.Usage, "--sort: unknown field (the value given is not shown); the fields are %s", strings.Join(allowed, ", "))
			}
			k := SortKey{Field: field}
			if hasDir {
				if dir != "asc" && dir != "desc" {
					return nil, exitcode.Newf(exitcode.Usage, "--sort: a direction must be asc or desc (the value given is not shown)")
				}
				d := gqltypes.SortDirection(dir)
				k.Direction = &d
			}
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
