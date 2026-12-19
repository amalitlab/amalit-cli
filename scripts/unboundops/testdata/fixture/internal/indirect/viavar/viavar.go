// Package viavar calls an operation through a variable.
package viavar

import "github.com/amalitlab/amalit-cli/v2/internal/api/gen"

func fetch() error {
	call := gen.Agents
	return call(nil)
}

var _ = fetch
