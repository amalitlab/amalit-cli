package node

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// rePriorityTag matches the read-priority tags (p0, p1, …) the spec corpus
// carries next to the "spec" tag.
var rePriorityTag = regexp.MustCompile(`^p[0-9]+$`)

// isGuardedTag reports whether removing the tag deserves a warning: the "spec"
// tag and the p<N> priority tags are structural, and losing one silently
// takes the node out of the spec corpus or off its read priority (cli#38).
func isGuardedTag(t string) bool { return t == "spec" || rePriorityTag.MatchString(t) }

// DroppedGuardWarnings names what a write removes from the stored node that
// is easy to lose by accident: each "spec" / p<N> tag the stored tags have and
// the replacement lacks (one warning per tag), and the data.version key the
// stored data has and the replacement lacks. newTags is nil when the write
// does not replace tags, and newData is nil when it does not replace data;
// either case warns about nothing. It never fails: unparseable stored data
// has no version to lose.
func DroppedGuardWarnings(storedTags []string, newTags []string, replaceTags bool, storedData, newData *json.RawMessage) []string {
	out := []string{}
	if replaceTags {
		kept := map[string]bool{}
		for _, t := range newTags {
			kept[t] = true
		}
		seen := map[string]bool{}
		for _, t := range storedTags {
			if isGuardedTag(t) && !kept[t] && !seen[t] {
				seen[t] = true
				out = append(out, fmt.Sprintf("the new tags drop the %q tag the stored node has.", t))
			}
		}
	}
	if newData != nil && hasVersionKey(storedData) && !hasVersionKey(newData) {
		out = append(out, "the new data drops data.version, which the stored node has.")
	}
	return out
}

func hasVersionKey(raw *json.RawMessage) bool {
	if raw == nil {
		return false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(*raw, &m) != nil {
		return false
	}
	_, ok := m["version"]
	return ok
}
