package cmdutil

import (
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// SortKey is one parsed `--sort` value: a field of the list's own sort enum and an optional direction ("" leaves
// the server's default, asc, to the server).
type SortKey struct {
	Field     string
	Direction string
}

// ParseSortKeys reads the values of a repeatable `--sort <field>[:<direction>]` flag (hadron-server#603, cor:api:120:02
// Sorting). The fields and directions are the generated schema enums of the list, passed in by the command: the CLI
// invents no key, no alias and no case folding, so a key the schema does not offer is a usage error (exit 2) before
// anything is sent. The order of the values is the order of the sort. A field given twice is NOT checked here: the
// server refuses it (BAD_USER_INPUT) and that refusal is shown, not pre-empted.
func ParseSortKeys(flag string, values, fields, directions []string) ([]SortKey, error) {
	keys := make([]SortKey, 0, len(values))
	for _, v := range values {
		field, dir, hasDir := strings.Cut(v, ":")
		if !contains(fields, field) {
			return nil, exitcode.Newf(exitcode.Usage, "%s names a field this list cannot sort by (the value given is not shown): use one of %s (nothing was sent)", flag, strings.Join(fields, ", "))
		}
		k := SortKey{Field: field}
		if hasDir {
			if !contains(directions, dir) {
				return nil, exitcode.Newf(exitcode.Usage, "%s names a direction that is not one (the value given is not shown): use %s (nothing was sent)", flag, strings.Join(directions, " or "))
			}
			k.Direction = dir
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// SortFlagUsage is the usage text of a `--sort` flag for a list whose fields are given.
func SortFlagUsage(fields []string) string {
	return fmt.Sprintf("sort by <field>[:asc|desc], repeatable, in order (fields: %s); left out, the server's order", strings.Join(fields, ", "))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
