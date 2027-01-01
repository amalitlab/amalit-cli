package question

import (
	"fmt"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// Codes an ask by App (`question ask --app`, cli#4731; amalit-server#9706) can be refused with that an ask of a log cannot.
const (
	codeNoDeciders        = "QUESTION_NO_DECIDERS"
	codeLogAmbiguous      = "QUESTION_LOG_AMBIGUOUS"
	codeAppNoSharedMemory = "QUESTION_APP_NO_SHARED_MEMORY"
)

// withAskByAppHint adds to a refusal of an ask by App the line that says what to run. The server's sentence stays as worded
// (cli#4734: the CLI keeps no wording of a question code), but it names GraphQL arguments (setAppQuestionDeciders, logRef) that a
// person at a terminal does not have, so the hint is the CLI's translation. The placeholder <app>, never the ref typed (#2898
// policy). Any other error is returned as it is. mapped is the error questionWriteError built from raw, the server's own.
func withAskByAppHint(mapped, raw error) error {
	code := api.ServerCodeOf(raw)
	var lines []string
	switch code {
	case codeNoDeciders:
		lines = append(lines, "hint: ask a manager of the App to choose its default deciders with `amalit question deciders set <app> --decider <user-id>,<user-id> --reason <text>`, then ask again")
	case codeLogAmbiguous:
		for _, l := range listedLogs(raw) {
			lines = append(lines, "  "+l)
		}
		lines = append(lines, "hint: name the log to ask in: `amalit question ask <log> --input-file <path>`; `amalit question log list --app <app>` gives each log's reference")
	case codeAppNoSharedMemory:
		lines = append(lines, "hint: ask in an existing log with `amalit question ask <log> --input-file <path>` (`amalit question log list --app <app>` lists them), or ask a manager of the App to give it a shared memory")
	default:
		return mapped
	}
	return api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped), "%s\n%s", mapped.Error(), strings.Join(lines, "\n")), raw)
}

// listedLogs is the logs QUESTION_LOG_AMBIGUOUS names in extensions.logs ({loc, name} each, at most 20), one "name  (loc)" line
// each, neutralised for a terminal. An answer without the extension lists none: the server's sentence carries them too.
func listedLogs(raw error) []string {
	v, ok := api.ErrorCodeExtensionValue(raw, codeLogAmbiguous, "logs")
	if !ok {
		return nil
	}
	items, _ := v.([]any)
	var out []string
	for _, it := range items {
		m, _ := it.(map[string]any)
		name, _ := m["name"].(string)
		loc, _ := m["loc"].(string)
		if name == "" && loc == "" {
			continue
		}
		out = append(out, fmt.Sprintf("%s  (%s)", output.SafeCell(name), output.SafeCell(loc)))
	}
	return out
}
