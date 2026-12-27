package hostpoller

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Keying a configured worker by its id (cli#4564, the follow-up of cli#4554).
//
// The `workers:` key of the host file is the reference a person wrote: a name, a URN or an id. A Worker's URN is a new one after a
// rename and the old text then names nothing (or another Worker), so a host file keyed by a URN is refused after a rename and
// the worktrees the poller recorded under that key are orphaned. The server's current answer to an ACCEPTED registration lists
// each accepted worker with its workerId. So after an accepted registration the poller rewrites the entry's key to that id (the
// reference stays as a comment) and moves the worktrees it created for it, and a rename then changes nothing for this host.
// A refused or failed registration rewrites nothing, and a file already keyed by id is left as written.
//
// Two files change, so the order is chosen for the failure in the middle: the state first, with the worktrees under the id AND
// still under the reference (and the pair noted); then the host file, atomically; then, once the poller has read the file keyed
// by id, the reference's own entry is merged in and dropped (finishRekeys). A failed write of either leaves the host file as it
// was, and the state's addition is removed again.

// rekeyWriteFile writes the host file for a rekey. A variable so a test can fail it.
var rekeyWriteFile = writeFileAtomic

// rekeyText is the textual rewrite; a variable so a test can make it produce a file that reads differently.
var rekeyText = rekeyYAML

// rekeyIDRE is what a worker id is accepted as before it is written into a file: plain, so it needs no escaping inside the
// double quotes it is written in. Anything else is left unrewritten.
var rekeyIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// writeFileAtomic replaces path (through a symlink, to the real file) with data, never leaving it half written.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	real := path
	if r, err := filepath.EvalSymlinks(path); err == nil {
		real = r
	}
	f, err := os.CreateTemp(filepath.Dir(real), ".host-config-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, real); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// rekeyCandidates are the configured references an accepted registration resolved to an id they are not keyed by. A worker
// that two entries name (a name and a URN, say, or a reference and the id itself) is left alone: two keys cannot become one.
func rekeyCandidates(sent []RegisteredWorker, ans RegisteredHost) []rekeyPair {
	var out []rekeyPair
	seenID, seenRef := map[string]bool{}, map[string]bool{}
	for _, w := range ans.Workers {
		id := w.WorkerID
		if !rekeyIDRE.MatchString(id) || seenID[id] {
			continue
		}
		var refs []string
		for _, s := range sent {
			if refMatches(s.Worker, w.WorkerID, w.URN, w.Name) {
				refs = append(refs, s.Worker)
			}
		}
		if len(refs) != 1 || refs[0] == id || seenRef[refs[0]] {
			continue
		}
		seenID[id], seenRef[refs[0]] = true, true
		out = append(out, rekeyPair{ref: refs[0], id: id})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ref < out[j].ref })
	return out
}

// rekeyAccepted rewrites the host file's keys after an accepted registration. It never fails a poll: a reason it did not
// rewrite is said once.
func (p *Poller) rekeyAccepted(c *Config, sent []RegisteredWorker, ans RegisteredHost) {
	if c.sourcePath == "" || p.rekeyOff {
		return // a configuration built in code or from the platform has no file to rewrite
	}
	p.rekeySayUnmatched(sent, ans)
	pairs := rekeyCandidates(sent, ans)
	if len(pairs) == 0 {
		return
	}
	raw, info, err := readConfigFile(c.sourcePath)
	if err != nil {
		p.rekeySay("", "the host file cannot be read: "+err.Error())
		return
	}
	if sha256.Sum256(raw) != c.sourceHash {
		return // the file changed since this configuration was read: the reload judges it first
	}
	newRaw, done, why := rekeyText(raw, pairs)
	for ref, reason := range why {
		p.rekeySay(ref, reason)
	}
	if len(done) == 0 {
		return
	}
	next, err := loadConfigBytes(c.sourcePath, newRaw)
	if err == nil {
		err = rekeyUnchanged(c, next, done)
	}
	if err != nil {
		p.rekeySay("", "the rewritten file would not match the one in force, so it was not written: "+printable(err.Error(), 300))
		return
	}
	undo, err := p.state.beginRekey(done)
	if err != nil {
		p.rekeySay("", "the state file cannot be written, so the host file was left as it is: "+printable(err.Error(), 300))
		return
	}
	if err := rekeyWriteFile(c.sourcePath, newRaw, info.Mode().Perm()); err != nil {
		if uerr := undo(); uerr != nil {
			p.log("state-failed", "", "", "", "taking back a rekey: "+uerr.Error())
		}
		p.rekeySay("", "the host file cannot be written, so it was left as it is: "+printable(err.Error(), 300))
		return
	}
	for _, d := range done {
		p.log("worker-rekeyed", "", "", "", fmt.Sprintf("%s is keyed by its id %s in the host file now; a rename no longer changes it", printable(d.ref, 120), d.id))
	}
}

// rekeyUnchanged judges that next is c with exactly the done references renamed to their ids: every entry equal, nothing else
// different.
func rekeyUnchanged(c, next *Config, done []rekeyPair) error {
	renamed := map[string]string{}
	for _, d := range done {
		renamed[d.ref] = d.id
	}
	if len(next.Workers) != len(c.Workers) {
		return fmt.Errorf("the workers differ in number")
	}
	for ref, w := range c.Workers {
		key := ref
		if id, ok := renamed[ref]; ok {
			key = id
		}
		got, ok := next.Workers[key]
		if !ok || !reflect.DeepEqual(got, w) {
			return fmt.Errorf("the entry %s does not read the same", printable(ref, 80))
		}
	}
	if changed := append(fixedChanges(c, next), reloadableChanges(c, next, "Workers")...); len(changed) > 0 {
		return fmt.Errorf("it also changes %s", strings.Join(changed, ", "))
	}
	return nil
}

// rekeySay says a reason a rekey did not happen, once for each distinct reason.
func (p *Poller) rekeySay(ref, why string) { p.rekeySayKind("worker-rekey-skipped", ref, why) }

// rekeySayKind is rekeySay under an event kind: a rewrite that could not be done is not the same event as a reference there was
// nothing to rewrite for. Each kind keeps its own once-only record.
func (p *Poller) rekeySayKind(kind, ref, why string) {
	key := kind + "|" + ref + "|" + why
	p.mu.Lock()
	if p.rekeySaid == nil {
		p.rekeySaid = map[string]bool{}
	}
	said := p.rekeySaid[key]
	p.rekeySaid[key] = true
	p.mu.Unlock()
	if said {
		return
	}
	if ref != "" {
		why = printable(ref, 120) + ": " + why
	}
	p.log(kind, "", "", "", "the host file keeps a worker's reference as written: "+why)
}

// finishRekeys completes the rekeys the configuration in force now shows (see State.finishRekey).
func (p *Poller) finishRekeys(c *Config) {
	if c.sourcePath == "" {
		return
	}
	if err := p.state.finishRekey(func(r string) bool { _, ok := c.Workers[r]; return ok }); err != nil {
		p.log("state-failed", "", "", "", err.Error())
	}
}

type yamlEdit struct {
	start, end int
	repl       string
}

// rekeyYAML renames the keys of the `workers:` mapping in raw, changing only each key's line: the key becomes the id in double
// quotes and the reference is kept as a comment (appended to the person's own comment on that line, if there is one). A pair
// whose key cannot be found and rewritten in place is left out, with the reason.
func rekeyYAML(raw []byte, pairs []rekeyPair) (out []byte, done []rekeyPair, why map[string]string) {
	why = map[string]string{}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		for _, p := range pairs {
			why[p.ref] = "the file is not a plain mapping"
		}
		return raw, nil, why
	}
	var workers *yaml.Node
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "workers" && top.Content[i+1].Kind == yaml.MappingNode && top.Content[i+1].Style&yaml.FlowStyle == 0 {
			workers = top.Content[i+1]
		}
	}
	if workers == nil {
		for _, p := range pairs {
			why[p.ref] = "the workers are not a block mapping"
		}
		return raw, nil, why
	}
	starts := lineStarts(raw)
	var edits []yamlEdit
	for _, p := range pairs {
		var key *yaml.Node
		for i := 0; i+1 < len(workers.Content); i += 2 {
			if k := workers.Content[i]; k.Kind == yaml.ScalarNode && k.Value == p.ref {
				key = k
			}
		}
		if key == nil || key.Anchor != "" || key.Alias != nil {
			why[p.ref] = "its key is not a plain entry of the workers block"
			continue
		}
		e, ok := keyEdit(raw, starts, key, p)
		if !ok {
			why[p.ref] = "its key line is written in a form this does not rewrite in place"
			continue
		}
		edits = append(edits, e)
		done = append(done, p)
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	out = append([]byte{}, raw...)
	for _, e := range edits {
		out = append(out[:e.start], append([]byte(e.repl), out[e.end:]...)...)
	}
	return out, done, why
}

func lineStarts(raw []byte) []int {
	starts := []int{0}
	for i, b := range raw {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// keyEdit is the replacement of one key's line from the key to the end of the line (a trailing carriage return stays).
func keyEdit(raw []byte, starts []int, key *yaml.Node, p rekeyPair) (yamlEdit, bool) {
	if key.Line < 1 || key.Line > len(starts) || key.Column < 1 {
		return yamlEdit{}, false
	}
	off := starts[key.Line-1]
	for i := 1; i < key.Column; i++ {
		if off >= len(raw) || raw[off] == '\n' {
			return yamlEdit{}, false
		}
		_, sz := utf8.DecodeRune(raw[off:])
		off += sz
	}
	tokens := []string{p.ref}
	if !strings.ContainsAny(p.ref, "\"'\\\n\r\t") {
		tokens = append(tokens, `"`+p.ref+`"`, `'`+p.ref+`'`)
	}
	token := ""
	for _, t := range tokens {
		if bytes.HasPrefix(raw[off:], []byte(t)) {
			token = t
			break
		}
	}
	if token == "" {
		return yamlEdit{}, false
	}
	j := off + len(token)
	for j < len(raw) && (raw[j] == ' ' || raw[j] == '\t') {
		j++
	}
	if j >= len(raw) || raw[j] != ':' {
		return yamlEdit{}, false
	}
	k := j + 1
	if k < len(raw) && raw[k] != ' ' && raw[k] != '\t' && raw[k] != '\r' && raw[k] != '\n' {
		return yamlEdit{}, false
	}
	end := k
	for end < len(raw) && raw[end] != '\n' {
		end++
	}
	tailEnd := end
	if tailEnd > k && raw[tailEnd-1] == '\r' {
		tailEnd--
	}
	rest := strings.TrimSpace(string(raw[k:tailEnd]))
	label := printable(p.ref, 80)
	var tail string
	switch {
	case rest == "":
		tail = " # was: " + label
	case strings.HasPrefix(rest, "#"):
		tail = " # was: " + label + "; " + strings.TrimSpace(strings.TrimPrefix(rest, "#"))
	default:
		return yamlEdit{}, false // a value on the key's line leaves no room for the ref as a comment: not rewritten
	}
	return yamlEdit{start: off, end: tailEnd, repl: `"` + p.id + `":` + tail}, true
}

// rekeySayUnmatched says, once, of each configured reference that no accepted worker of the answer is (and the server did not
// refuse by name): it is left as written. An old name of a renamed Worker is such a reference; the exact match is by id, URN or
// the Worker's current name, the one refFor uses.
func (p *Poller) rekeySayUnmatched(sent []RegisteredWorker, ans RegisteredHost) {
	refused := map[string]bool{}
	for _, r := range ans.Refused {
		refused[r.Worker] = true
	}
	for _, s := range sent {
		if refused[s.Worker] {
			continue // reportRefused says it
		}
		matched := false
		for _, w := range ans.Workers {
			if refMatches(s.Worker, w.WorkerID, w.URN, w.Name) {
				matched = true
			}
		}
		if !matched {
			p.rekeySayKind("worker-rekey-unmatched", s.Worker, "no accepted worker of the server's answer is this reference (by id, URN or current name), so it is left as written")
		}
	}
}
