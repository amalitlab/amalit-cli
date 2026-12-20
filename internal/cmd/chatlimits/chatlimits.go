// Package chatlimits carries the lower chat turn and judge limits an Agent and an
// App may store (hadron-server#6103, cli#3709). The server stores one JSON object
// that REPLACES all limits, so a write reads the stored object, applies the change
// and sends the merged result: setting or clearing one limit keeps the others.
//
// The CLI never copies the platform maxima: it names the seven keys (the SDL's
// contract), checks only that a value is a positive whole number, and leaves "no
// greater than the maximum" to the server, whose field error it shows.
package chatlimits

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/spf13/cobra"
)

// Keys are the seven limits, in the order the help and the read-back list them.
var Keys = []string{"inputChars", "historyMessages", "historyChars", "outputTokens", "judgeOutputTokens", "modelCallMs", "requestMs"}

// Flags holds the flag values; Register binds them on a command.
type Flags struct {
	set      []string
	clear    []string
	clearAll bool
}

// Register adds --chat-limit, --clear-chat-limit and --clear-chat-limits.
func (f *Flags) Register(cmd *cobra.Command, what string) {
	fl := cmd.Flags()
	fl.StringArrayVar(&f.set, "chat-limit", nil, "set a lower chat limit on this "+what+" as KEY=N (a positive whole number; repeatable). KEY is one of "+strings.Join(Keys, ", ")+". The server refuses a value above its platform maximum; other stored limits are kept")
	fl.StringArrayVar(&f.clear, "clear-chat-limit", nil, "unset one chat limit on this "+what+" by KEY (repeatable); other stored limits are kept")
	fl.BoolVar(&f.clearAll, "clear-chat-limits", false, "unset every chat limit on this "+what+" (sends null)")
}

// Plan is the requested change; nil means no chat-limit flag was given.
type Plan struct {
	set      map[string]int64
	clear    []string
	clearAll bool
}

// Plan validates the flags locally (exit 2, nothing sent) and returns the change.
func (f *Flags) Plan() (*Plan, error) {
	if len(f.set) == 0 && len(f.clear) == 0 && !f.clearAll {
		return nil, nil
	}
	p := &Plan{set: map[string]int64{}, clearAll: f.clearAll}
	for _, kv := range f.set {
		key, val, ok := strings.Cut(kv, "=")
		key = strings.TrimSpace(key)
		if !ok {
			return nil, exitcode.Newf(exitcode.Usage, "--chat-limit %q: write it as KEY=N, with KEY one of %s", kv, strings.Join(Keys, ", "))
		}
		if !slices.Contains(Keys, key) {
			return nil, exitcode.Newf(exitcode.Usage, "--chat-limit: %q is not a chat limit; the limits are %s", key, strings.Join(Keys, ", "))
		}
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		if err != nil || n < 1 {
			return nil, exitcode.Newf(exitcode.Usage, "--chat-limit %s: %q is not a positive whole number", key, val)
		}
		if _, dup := p.set[key]; dup {
			return nil, exitcode.Newf(exitcode.Usage, "--chat-limit %s is given twice", key)
		}
		p.set[key] = n
	}
	for _, key := range f.clear {
		key = strings.TrimSpace(key)
		if !slices.Contains(Keys, key) {
			return nil, exitcode.Newf(exitcode.Usage, "--clear-chat-limit: %q is not a chat limit; the limits are %s", key, strings.Join(Keys, ", "))
		}
		if _, both := p.set[key]; both {
			return nil, exitcode.Newf(exitcode.Usage, "--chat-limit %s and --clear-chat-limit %s are mutually exclusive", key, key)
		}
		p.clear = append(p.clear, key)
	}
	if f.clearAll && (len(p.set) > 0 || len(p.clear) > 0) {
		return nil, exitcode.Newf(exitcode.Usage, "--clear-chat-limits cannot be combined with --chat-limit or --clear-chat-limit")
	}
	return p, nil
}

// Names are the fields shown in a confirmation and in a DTO's changed list.
func (p *Plan) Names() []string {
	if p.clearAll {
		return []string{"chatTurnLimits (cleared)"}
	}
	var out []string
	for _, k := range Keys {
		if _, ok := p.set[k]; ok {
			out = append(out, "chatTurnLimits."+k)
		}
		if slices.Contains(p.clear, k) {
			out = append(out, "chatTurnLimits."+k+" (cleared)")
		}
	}
	return out
}

// Merge applies the plan to the stored object (nil or JSON null reads as none) and
// returns what to send: the merged object, or null when nothing is left. A stored
// key the CLI does not know is kept as it is; a stored value that is not an object
// is refused rather than overwritten.
func (p *Plan) Merge(stored json.RawMessage) (json.RawMessage, error) {
	cur := map[string]json.RawMessage{}
	if t := bytes.TrimSpace(stored); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
		if err := json.Unmarshal(t, &cur); err != nil {
			return nil, exitcode.Newf(exitcode.Error, "the server's stored chat limits are not an object, so nothing was changed: %v", err)
		}
	}
	if p.clearAll {
		cur = map[string]json.RawMessage{}
	}
	for _, k := range p.clear {
		delete(cur, k)
	}
	for k, v := range p.set {
		cur[k] = json.RawMessage(strconv.FormatInt(v, 10))
	}
	if len(cur) == 0 {
		return json.RawMessage("null"), nil
	}
	return json.Marshal(cur) // map keys marshal sorted
}

// Limits is the stable --json shape of a stored object: every key the CLI knows,
// omitted when unset. Unknown stored keys are not echoed.
type Limits map[string]int64

// Parse reads the stored object into Limits (nil when none is stored).
func Parse(stored json.RawMessage) (Limits, error) {
	t := bytes.TrimSpace(stored)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return nil, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(t, &raw); err != nil {
		return nil, fmt.Errorf("chat limits are not an object: %w", err)
	}
	out := Limits{}
	for _, k := range Keys {
		v, ok := raw[k]
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(string(bytes.TrimSpace(v)), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("chat limit %s is not a whole number: %s", k, v)
		}
		out[k] = n
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// Write prints the stored limits, each beside the platform maximum when the server
// reported it. It prints what this side stores, not the effective value.
func Write(w io.Writer, stored Limits, maxima Limits) error {
	if len(stored) == 0 {
		_, err := fmt.Fprintln(w, "Chat limits: none set (the platform maximums apply)")
		return err
	}
	if _, err := fmt.Fprintln(w, "Chat limits (stored here; the effective value is the lowest of the Agent, the App and the platform maximum):"); err != nil {
		return err
	}
	keys := make([]string, 0, len(stored))
	for k := range stored {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return slices.Index(Keys, keys[i]) < slices.Index(Keys, keys[j]) })
	for _, k := range keys {
		line := fmt.Sprintf("  %s: %d", k, stored[k])
		if m, ok := maxima[k]; ok {
			line += fmt.Sprintf(" (platform maximum %d)", m)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// Hidden reports whether a stored object holds something Parse cannot show: a value that does
// not read, or an object with no key this CLI knows. A caller must not print "none set" over it.
func Hidden(stored json.RawMessage) bool {
	t := bytes.TrimSpace(stored)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return false
	}
	l, err := Parse(t)
	if err != nil {
		return true
	}
	if len(l) > 0 {
		return false
	}
	var raw map[string]json.RawMessage
	return json.Unmarshal(t, &raw) != nil || len(raw) > 0
}

// ParseOrNote reads a stored object the server answered with. A reply this CLI cannot read, or
// that holds only keys it does not know, is said on errOut; the caller then must not print
// "none set" (see Hidden), so that line never stands over a value that exists (cli#3709, #4172).
func ParseOrNote(errOut io.Writer, stored json.RawMessage) Limits {
	l, err := Parse(stored)
	switch {
	case err != nil:
		fmt.Fprintf(errOut, "note: the chat turn limits in the server's reply could not be read (%v); they are not shown\n", err)
	case Hidden(stored):
		fmt.Fprintln(errOut, "note: the server's reply holds chat turn limits this CLI does not know; they are not shown")
	}
	return l
}
