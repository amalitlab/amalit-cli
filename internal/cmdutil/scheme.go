package cmdutil

import (
	"strings"

	urnlib "github.com/amalitlab/urn-lib-go"
)

// Every literal URN check in the CLI reads the three schemes alike: ama: is the
// canonical one the library emits, hrn: and the legacy urn: are accepted on
// input forever (cor:urn:010, urn-lib-go#48, cli#4311). A check written against
// one spelling ("hrn:worker:") silently stops matching the day the library
// normalizes input to another, so the checks go through here instead.

// NodeURNPrefix is the scheme and type word of a node URN as the CLI emits it.
const NodeURNPrefix = urnlib.CanonicalScheme + ":node:"

// legacyNodeURNPrefix is the hrn: spelling of a node URN, the one `node get`
// printed before ama: became canonical (cli#4311).
const legacyNodeURNPrefix = "hrn:node:"

// HasURNType reports whether ref is spelled as a URN of the given type word
// ("worker", "app", "node", "agent", …) in any of the three schemes. Case is
// ignored, as the callers that lower-cased before their own prefix test did.
// Only the spelling is tested; whether it names anything is the server's answer.
func HasURNType(ref, typ string) bool {
	normalized := urnlib.NormalizeScheme(strings.ToLower(strings.TrimSpace(ref)))
	return strings.HasPrefix(normalized, urnlib.CanonicalScheme+":"+typ+":")
}
