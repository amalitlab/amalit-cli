package team

import (
	"os"
	"strings"
	"unicode/utf8"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/spf13/cobra"
)

// accountLabelEnv is the environment variable a host launcher (or the person) sets to name the
// subscription account a session runs on, when --account-label is not given.
const accountLabelEnv = "AMALIT_ACCOUNT_LABEL"

// maxAccountLabelBytes is the server's bound on SessionInput.accountLabel (amalit-server#7987).
const maxAccountLabelBytes = 64

// accountLabelArg is the label a session start or resume sends (amalit-cli#4387): --account-label, else
// $AMALIT_ACCOUNT_LABEL, else nil (the field is then omitted; the server reads omitted as "none"). It is
// sent as given, nothing inferred from the usage YAML or an account profile name (the coordinator's
// choice, team chat #205392). The server records it once, at a start, and never changes it after, so the
// CLI reports nothing about attribution.
//
// The server's rule is applied first (trimmed; not blank; no "@", since a label is never an email
// address; no control character; at most 64 bytes), so a refused label never leaves the machine, and
// the value is never echoed in the refusal.
func accountLabelArg(cmd *cobra.Command, flagValue string) (*string, error) {
	source, v := "--account-label", flagValue
	if !cmd.Flags().Changed("account-label") {
		env, ok := os.LookupEnv(accountLabelEnv)
		if !ok || env == "" {
			return nil, nil
		}
		source, v = "$"+accountLabelEnv, env
	}
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return nil, exitcode.Newf(exitcode.Usage, "%s must not be blank; omit it to record no account", source)
	case strings.Contains(v, "@"):
		return nil, exitcode.Newf(exitcode.Usage, "%s is a label, never an email address: it must not contain @ (the value is not shown)", source)
	case len(v) > maxAccountLabelBytes:
		return nil, exitcode.Newf(exitcode.Usage, "%s is at most %d bytes (the value is not shown)", source, maxAccountLabelBytes)
	}
	// The server's own rule: invalid UTF-8 and the C0 controls and DEL are refused, nothing more (a C1
	// control or a non-ASCII letter is a legal label).
	if !utf8.ValidString(v) {
		return nil, exitcode.Newf(exitcode.Usage, "%s must be valid UTF-8 (the value is not shown)", source)
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return nil, exitcode.Newf(exitcode.Usage, "%s must not contain a control character (the value is not shown)", source)
		}
	}
	return &v, nil
}
