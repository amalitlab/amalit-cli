package cmdutil

import (
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// ContextNote is the words a settings writer's success line appends so the reader sees where the value went: while a
// context is active the write lands in it, not at the top level of config.toml (cli#4385). It is empty with none active,
// so those lines read as they always did.
func ContextNote(cfg *config.Config) string {
	if name := cfg.ActiveContext(); name != "" {
		return " (in context " + output.SafeCell(name) + ")"
	}
	return ""
}
