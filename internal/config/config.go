// Package config reads and writes ~/.config/amalit/config.toml.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
	"github.com/spf13/viper"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// DefaultServer is the hosted Hadron platform's API server (the
// GraphQL + OAuth host; us.amalit.ai itself is the portal).
const DefaultServer = "https://api-us.amalit.ai"

// Keys lists the settings amalit config get/set accepts.
//
// It is also the ALLOW-LIST for `amalit config set`, which is a generic
// key-value writer; it validates the skills.installPrompt boolean, but does not
// resolve references. Several keys have a
// dedicated setter that does — `org use` checks membership, `scope use` checks
// the value resolves, `app set-active` shape-checks the ref — so `config set`
// is deliberately the UNVERIFIED path for all of them (@copilot, #597).
//
// That is a choice, not an oversight: routing the generic setter through each
// key's resolver would give one command a dozen different failure modes and a
// network dependency, and would remove the only way to fix a config offline.
// The per-key descriptions say which setter verifies what, so the trade is
// visible where a reader meets it.
var Keys = map[string]string{
	"skills.installPrompt": "offer skill installation after login (true by default; false silences the offer)",
	"server":               "Hadron server base URL",
	"context":              "active context (set via amalit context use); a context bundles server, app, memory, spec_memory, org and scope for one server",
	"app":                  "default App sent with requests — an App id or hrn:app:<root>:<slug> (set via amalit app set-active)",
	"memory":               "default memory URN or ID (set via amalit memory set-active)",
	"spec_memory":          "default memory for spec commands (set via amalit spec use); overrides the global memory for `amalit spec`",
	"org":                  "active organization — an organization root, URN or id (set via amalit org use, which verifies membership; `config set` does not); what `--scope global` resolves against",
	"scope":                "default search scope — a scope name, id, `app` or `global` (set via amalit scope use, which verifies it resolves; `config set` does not); applied when `amalit search` is run without --scope",
}

// ContextKeys are the settings a context may hold. "context" itself and
// skills.installPrompt are machine-wide and never live in a context.
var ContextKeys = []string{"server", "app", "memory", "spec_memory", "org", "scope"}

// EnvContext names the environment variable that selects a context for one
// process (it wins over the saved "context" key; the --context flag wins over it).
const EnvContext = "AMALIT_CONTEXT"

type Config struct {
	v    *viper.Viper
	path string

	// contexts are the [contexts.<name>] tables, kept outside viper so write()
	// can round-trip them whole.
	contexts map[string]map[string]string
	// context is the active context name ("" = none). contextErr is set when it
	// names a context that does not exist: Factory.Config refuses then, so a
	// stale name can never silently fall back to another server.
	context    string
	contextErr error
	// serverOverride is the --server flag of this process ("" = none).
	serverOverride string
}

// Load reads the config file if it exists; a missing file yields an
// all-defaults config.
func Load() (*Config, error) {
	path, err := File()
	if err != nil {
		return nil, err
	}
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("toml")
	v.SetDefault("server", DefaultServer)
	if err := v.ReadInConfig(); err != nil {
		// A missing config file means all-defaults; anything else
		// (permissions, parse errors) is a real failure.
		var notFound viper.ConfigFileNotFoundError
		if !os.IsNotExist(err) && !errors.As(err, &notFound) {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
	}
	c := &Config{v: v, path: path}
	c.loadContexts()
	c.selectContext(os.Getenv(EnvContext))
	return c, nil
}

// loadContexts reads the [contexts.*] tables out of the viper copy.
func (c *Config) loadContexts() {
	c.contexts = map[string]map[string]string{}
	for name, raw := range c.v.GetStringMap("contexts") {
		tbl, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		vals := map[string]string{}
		for k, val := range tbl {
			if str, ok := val.(string); ok && str != "" {
				vals[k] = str
			}
		}
		c.contexts[name] = vals
	}
}

// selectContext picks the active context: the given name (env or flag) when
// non-empty, else the saved "context" key. An unknown name records contextErr.
func (c *Config) selectContext(name string) {
	if name == "" {
		name = c.v.GetString("context")
	}
	c.context, c.contextErr = "", nil
	if name == "" {
		return
	}
	c.context = name
	if _, ok := c.contexts[name]; !ok {
		c.contextErr = c.UnknownContext()
	}
}

// UseContext makes name the active context for this process (the --context
// flag). An unknown name is refused. "" leaves the selection unchanged.
func (c *Config) UseContext(name string) error {
	if name == "" {
		return nil
	}
	c.selectContext(name)
	return c.contextErr
}

// ContextErr is non-nil when the selected context does not exist.
func (c *Config) ContextErr() error { return c.contextErr }

// ActiveContext is the selected context's name, or "" for none.
func (c *Config) ActiveContext() string { return c.context }

// Contexts returns a copy of every context's values, by name.
func (c *Config) Contexts() map[string]map[string]string {
	out := map[string]map[string]string{}
	for n, vals := range c.contexts {
		cp := map[string]string{}
		for k, val := range vals {
			cp[k] = val
		}
		out[n] = cp
	}
	return out
}

func (c *Config) contextNames() string {
	if len(c.contexts) == 0 {
		return "none defined"
	}
	names := make([]string, 0, len(c.contexts))
	for n := range c.contexts {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

// ValidContextName allows lowercase letters, digits, '-' and '_' (no dots:
// viper treats a dot as a key separator).
func ValidContextName(name string) bool {
	if name == "" || len(name) > 40 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// get returns a setting's effective saved value.
//
// With no context active it is the top-level value, as it always was. With one
// active, a saved setting belongs to a server (an App, memory or org of one
// server means nothing, or something else, on another), so a source applies
// only when ITS server is the server this command will use (sameServer: the
// scheme, host and port all equal, cli#4438):
//   - the active context's values, when its server (else the top-level one,
//     which a context without its own server shares) is that server;
//   - the top-level values, when the top-level server is that server.
//
// So a context made for a second server never sends the first server's App,
// memory or org to it, and --server / AMALIT_SERVER naming another host drops
// the saved values that belonged to the one it replaced (cli#4383). So does an
// http spelling of an https server, or the reverse (cli#4438). The rule governs
// saved settings only: the stored credential is chosen by auth.Host, which still
// ignores the scheme (cli#4451).
func (c *Config) get(key string) string {
	if c.context == "" || key == "context" || key == "server" {
		if c.context != "" && key == "server" {
			if val := c.contexts[c.context]["server"]; val != "" {
				return val
			}
		}
		return c.v.GetString(key)
	}
	eff := c.effectiveServer()
	top := c.v.GetString("server")
	ctxServer := c.contexts[c.context]["server"]
	if ctxServer == "" {
		ctxServer = top
	}
	if sameServer(ctxServer, eff) {
		if val := c.contexts[c.context][key]; val != "" {
			return val
		}
	}
	if sameServer(top, eff) {
		return c.v.GetString(key)
	}
	return ""
}

// effectiveServer is the server a command will talk to: the --server flag, then
// AMALIT_SERVER, then the active context's server, then the top-level one.
func (c *Config) effectiveServer() string {
	if c.serverOverride != "" {
		return c.serverOverride
	}
	if env := os.Getenv("AMALIT_SERVER"); env != "" {
		return env
	}
	return c.configuredServer()
}

// EnvLaunchedServer is the server the host poller launched this agent against
// (cli#4405). It is the poller's own variable (hostpoller.LaunchedServerEnvVar
// is pinned equal to this); the config package cannot import the poller.
const EnvLaunchedServer = "AMALIT_LAUNCHED_SERVER"

// configuredServer is the server the saved configuration names, and failing
// that the one this agent was launched against, and failing that the default.
//
// The full precedence, highest first (cli#4405):
//  1. the --server flag (Factory.Server, SetServerOverride);
//  2. AMALIT_SERVER;
//  3. the active context's server;
//  4. a server written in the config file;
//  5. AMALIT_LAUNCHED_SERVER, the server the host poller launched the agent for;
//  6. the hosted default.
//
// It applies to every command of the launched agent's tree, not only the resume
// paths: a moved worker has no sign-in to the default server for any of them. A
// run against another server (a disposable stack, a QA check) names it with
// --server, AMALIT_SERVER or a context, which all win. It is only read here, so
// it is never written to config.toml.
//
// The launched server therefore stands in only for the DEFAULT: a person or
// host that chose a server by any explicit means keeps it, and a person's own
// shell (no launched variable) is unchanged. It names a server and nothing
// else: no credential is read from it, so a host with no sign-in to that server
// is refused naming it ("not signed in to <server>") and never falls back to
// the default server or another sign-in.
func (c *Config) configuredServer() string {
	if c.context != "" && c.contexts[c.context]["server"] != "" {
		return c.get("server")
	}
	if c.v.InConfig("server") && strings.TrimSpace(c.v.GetString("server")) != "" {
		return c.get("server")
	}
	if launched := strings.TrimSpace(os.Getenv(EnvLaunchedServer)); launched != "" {
		return launched
	}
	return c.get("server")
}

// SetServerOverride records the --server flag for this process, so settings
// that belong to another host are not applied to it.
func (c *Config) SetServerOverride(server string) { c.serverOverride = server }

// sameServer reports whether two server values name the same server for the host rule: the same scheme, host and port
// once serverKey has normalized both. A value that cannot be read matches nothing, not even an identical unreadable
// value, so a source whose server cannot be read never lends its settings (it fails closed, cli#4438).
func sameServer(a, b string) bool {
	ka, okA := serverKey(a)
	kb, okB := serverKey(b)
	return okA && okB && ka == kb
}

// serverKey names the server a value points at, for the host rule: the scheme and host lowercased, a scheme-less value
// read as https, and a default port (443 for https, 80 for http) dropped, so "API.example.com" and
// "HTTPS://api.example.com:443/x" are the same server as "https://api.example.com", while "http://api.example.com" is
// another one: http and https are different origins (cli#4438, QAAT). An empty value is the empty key. ok is false for a
// value that cannot be read (no host after parsing).
func serverKey(raw string) (key string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	withScheme := raw
	if !strings.Contains(raw, "://") {
		withScheme = "https://" + raw
	}
	u, err := url.Parse(withScheme)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if port == "" || (port == "443" && scheme == "https") || (port == "80" && scheme == "http") {
		return scheme + "://" + host, true
	}
	return scheme + "://" + net.JoinHostPort(host, port), true
}

// SetContext creates or replaces one key of a named context (value "" removes
// it), persisting the file. It never changes the active selection.
func (c *Config) SetContext(name, key, value string) error {
	if !ValidContextName(name) {
		return exitcode.Newf(exitcode.Usage, "a context name must be lowercase letters, digits, '-' or '_' (up to 40; the value is not shown)")
	}
	if !isContextKey(key) {
		return exitcode.Newf(exitcode.Usage, "that key cannot be set in a context (allowed: %s)", strings.Join(ContextKeys, ", "))
	}
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		current := c.contexts[name] // nil for a new context: nothing is created until the write is accepted
		next := withContextValues(current, map[string]string{key: value})
		if err := refuseServerlessSettings(name, current, next); err != nil {
			return err
		}
		c.contexts[name] = next
		return c.write()
	})
}

// SetContextValues applies several keys of one context in a single locked write (a value "" removes its key), so a
// refused key leaves the file exactly as it was. Like SetContext it never changes the active selection.
func (c *Config) SetContextValues(name string, values map[string]string) error {
	if !ValidContextName(name) {
		return exitcode.Newf(exitcode.Usage, "a context name must be lowercase letters, digits, '-' or '_' (up to 40; the value is not shown)")
	}
	for k := range values {
		if !isContextKey(k) {
			return exitcode.Newf(exitcode.Usage, "that key cannot be set in a context (allowed: %s)", strings.Join(ContextKeys, ", "))
		}
	}
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		if c.contexts[name] == nil {
			// Only a caller that gives the context a server is creating it. Anything else met a context that was
			// removed since the caller looked, and must not bring it back without one.
			if values["server"] == "" {
				return exitcode.Newf(exitcode.NotFound, "that context no longer exists (another command removed it); nothing was written")
			}
			c.contexts[name] = map[string]string{}
		}
		current := c.contexts[name]
		next := withContextValues(current, values)
		// The invariant lives here, under the lock and on the freshly reloaded file, so no caller (context unset, context
		// add, a direct call) can race it: no write leaves a context with settings and no server of its own.
		if err := refuseServerlessSettings(name, current, next); err != nil {
			return err
		}
		c.contexts[name] = next
		return c.write()
	})
}

// UnknownContext is the refusal for a context name that does not exist where a command is given or selects one: usage
// (exit 2), naming the known ones and how to clear a stale saved choice. Every command that looks a context up by name
// returns it (show, use, unset, a selected --context or AMALIT_CONTEXT) except RemoveContext, which keeps its not-found
// exit (4) for a name to delete that is not there.
func (c *Config) UnknownContext() error {
	return exitcode.Newf(exitcode.Usage, "that context does not exist (known: %s); list them with 'amalit context list', clear a stale saved one with 'amalit context use --none'", c.contextNames())
}

// RemoveContext deletes a context; if it was the saved active one the saved
// selection is cleared too.
func (c *Config) RemoveContext(name string) error {
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		if _, ok := c.contexts[name]; !ok {
			return exitcode.Newf(exitcode.NotFound, "that context does not exist (known: %s)", c.contextNames())
		}
		delete(c.contexts, name)
		if c.v.GetString("context") == name {
			c.v.Set("context", "")
		}
		return c.write()
	})
}

// SetActiveContext saves the active context ("" clears it).
func (c *Config) SetActiveContext(name string) error {
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		if name != "" {
			if _, ok := c.contexts[name]; !ok {
				return c.UnknownContext()
			}
		}
		c.v.Set("context", name)
		return c.write()
	})
}

// IsContextKey reports whether a context can hold the key (server, app, memory, spec_memory, org, scope).
func IsContextKey(key string) bool { return isContextKey(key) }

func isContextKey(key string) bool {
	for _, k := range ContextKeys {
		if k == key {
			return true
		}
	}
	return false
}

// Server returns the configured server base URL, with the
// AMALIT_SERVER environment variable taking precedence.
func (c *Config) Server() string {
	if env := os.Getenv("AMALIT_SERVER"); env != "" {
		return env
	}
	return c.configuredServer()
}

// App returns the default App URN, or "" for no App context.
func (c *Config) App() string { return c.get("app") }

// Memory returns the default memory URN or ID, or "" for no memory context.
func (c *Config) Memory() string { return c.get("memory") }

// Scope returns the default search scope, or "" for none.
//
// A search that applies this instead of the caller's flag MUST say so: it
// changes what a flagless `amalit search` returns, and a narrowing the reader
// did not ask for and cannot see is indistinguishable from missing data.
func (c *Config) Scope() string { return c.get("scope") }

// Org returns the active organization ref, or "" for none.
//
// Not shape-checked on read. An organization is addressed by its root
// (acme.com), its URN or its id, and the server resolves all three — there is
// no client-side grammar here to enforce, and inventing one would reject refs
// the server accepts.
func (c *Config) Org() string { return c.get("org") }

// SpecMemory returns the default memory for `amalit spec` commands, with the
// AMALIT_SPEC_MEMORY environment variable taking precedence over the
// spec_memory config key. Empty means no spec-specific default (callers then
// fall back to the global Memory()). The spec corpus is usually a fixed memory
// distinct from the global active memory, so it gets its own default.
func (c *Config) SpecMemory() string {
	if env := os.Getenv("AMALIT_SPEC_MEMORY"); env != "" {
		return env
	}
	return c.get("spec_memory")
}

// SkillsInstallPrompt defaults to true; only a configured false silences the
// automatic offer. Explicit login flags take precedence at the command layer.
func (c *Config) SkillsInstallPrompt() bool {
	return !c.v.IsSet("skills.installPrompt") || c.v.GetBool("skills.installPrompt")
}

// Get returns a known key's value.
func (c *Config) Get(key string) (string, error) {
	if _, ok := Keys[key]; !ok {
		return "", exitcode.Newf(exitcode.Usage, "unknown config key %q (known keys: %s)", key, knownKeys())
	}
	if key == "skills.installPrompt" {
		return strconv.FormatBool(c.SkillsInstallPrompt()), nil
	}
	if key == "context" {
		// The context this process uses: --context and AMALIT_CONTEXT win over the saved name.
		return c.context, nil
	}
	return c.get(key), nil
}

// Set updates a known key and persists the file with 0600 perms. The whole
// reload→mutate→write runs under the config-dir lock and re-reads the file
// fresh, so a concurrent writer changing a different key isn't clobbered (#118).
func (c *Config) Set(key, value string) error {
	if key == "skills.installPrompt" {
		if value == "" {
			return c.Unset(key)
		}
		if _, err := strconv.ParseBool(value); err != nil {
			return exitcode.Newf(exitcode.Usage, "skills.installPrompt must be true or false")
		}
	}

	if _, ok := Keys[key]; !ok {
		return exitcode.Newf(exitcode.Usage, "unknown config key %q (known keys: %s)", key, knownKeys())
	}
	if key == "context" {
		return c.SetActiveContext(value)
	}
	if key == "server" && value != "" && !ValidServerURL(value) {
		return exitcode.Newf(exitcode.Usage, "server must be an http(s) URL with a host (the value is not shown)")
	}
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		if c.context != "" && isContextKey(key) {
			// An active context owns these settings: write into it, so a
			// 'app set-active' made for one server cannot leak into another.
			// Another process may have removed it since this one loaded: do
			// not bring it back half-filled.
			if c.contexts[c.context] == nil {
				return exitcode.Newf(exitcode.NotFound, "the active context no longer exists (another command removed it); nothing was written")
			}
			next := withContextValues(c.contexts[c.context], map[string]string{key: value})
			if err := refuseServerlessSettings(c.context, c.contexts[c.context], next); err != nil {
				return err
			}
			c.contexts[c.context] = next
			return c.write()
		}
		c.v.Set(key, value)
		return c.write()
	})
}

// ValidServerURL is the one definition of a value that can name a server: an http or https URL with a host. `context add
// --server` and `config set server` both call it, so the two cannot drift; each keeps its own refusal wording.
func ValidServerURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// withContextValues returns a copy of a context's settings with values applied (a value "" removes its key; loadContexts has
// already dropped stored empties, so every value in current is a setting). It never edits its input, so a refused write leaves the stored context as
// it was.
func withContextValues(current, values map[string]string) map[string]string {
	next := make(map[string]string, len(current)+len(values))
	for k, v := range current {
		next[k] = v
	}
	for k, v := range values {
		if v == "" {
			delete(next, k)
		} else {
			next[k] = v
		}
	}
	return next
}

// refuseServerlessSettings is the one server rule behind every write to a context (amalit-cli#4439, QAAS: no server-less
// context holds settings). It judges the result: next, the settings the context would hold, may not have settings and no
// server of its own. Settings belong to a named server; without one they would silently apply to the machine-wide server.
// The only server-less context is an empty one.
//
// One exception, for a file an older CLI wrote: a context that is already server-less may shrink (every setting of next is
// one it already held), so it can be pared down key by key to empty. Nothing may be added to it or changed in it.
//
// current is what the context holds now (nil for a new one). Call it with the lock held, on the freshly reloaded file,
// before storing anything.
func refuseServerlessSettings(name string, current, next map[string]string) error {
	if next["server"] != "" || len(next) == 0 {
		return nil
	}
	if current["server"] == "" && onlyRemovals(current, next) {
		return nil
	}
	if current["server"] != "" {
		return exitcode.Newf(exitcode.Usage, "context %s: its settings belong to its server, so the server stays while it holds any: unset its other settings first ('amalit context unset %s <key>'), or remove the context ('amalit context rm %s')", name, name, name)
	}
	return exitcode.Newf(exitcode.Usage, "context %s has no server, and a context with settings must have one: run 'amalit context add %s --server <url>' first, or remove the context ('amalit context rm %s')", name, name, name)
}

// onlyRemovals reports whether every setting of next is one current already holds with the same value.
func onlyRemovals(current, next map[string]string) bool {
	for k, v := range next {
		if current[k] != v {
			return false
		}
	}
	return true
}

// Unset removes a key and persists the file (locked + fresh-read, as Set).
func (c *Config) Unset(key string) error {
	if _, ok := Keys[key]; !ok {
		return exitcode.Newf(exitcode.Usage, "unknown config key %q (known keys: %s)", key, knownKeys())
	}
	return WithLock(func() error {
		if err := c.reload(); err != nil {
			return err
		}
		if c.context != "" && isContextKey(key) {
			if c.contexts[c.context] == nil {
				return exitcode.Newf(exitcode.NotFound, "the active context no longer exists (another command removed it); nothing was changed")
			}
			next := withContextValues(c.contexts[c.context], map[string]string{key: ""})
			if err := refuseServerlessSettings(c.context, c.contexts[c.context], next); err != nil {
				return err
			}
			c.contexts[c.context] = next
			return c.write()
		}
		// viper has no delete; rebuild the settings map without the key.
		settings := map[string]any{}
		for k := range Keys {
			if k == key {
				continue
			}
			if c.v.IsSet(k) && c.v.GetString(k) != "" {
				settings[k] = c.v.Get(k)
			}
		}
		fresh := viper.New()
		fresh.SetConfigFile(c.path)
		fresh.SetConfigType("toml")
		fresh.SetDefault("server", DefaultServer)
		for k, val := range settings {
			fresh.Set(k, val)
		}
		c.v = fresh
		return c.write()
	})
}

// reload re-reads the config file into c.v, so a mutation under WithLock is
// applied on top of the latest on-disk state rather than a possibly-stale
// in-memory copy from Load().
func (c *Config) reload() error {
	v := viper.New()
	v.SetConfigFile(c.path)
	v.SetConfigType("toml")
	v.SetDefault("server", DefaultServer)
	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if !os.IsNotExist(err) && !errors.As(err, &notFound) {
			return fmt.Errorf("reading %s: %w", c.path, err)
		}
	}
	c.v = v
	keep, keepErr := c.context, c.contextErr
	c.loadContexts()
	c.context, c.contextErr = keep, keepErr
	return nil
}

// All returns every known key with its effective value.
func (c *Config) All() map[string]string {
	out := map[string]string{}
	for k := range Keys {
		out[k], _ = c.Get(k)
	}
	return out
}

func (c *Config) write() error {
	if _, err := EnsureDir(); err != nil {
		return err
	}
	// Persist only meaningful known keys — never pin the current default server
	// (viper.IsSet treats a default as set, so a later CLI changing the default
	// would be masked by an old pinned value). A server equal to the default is
	// omitted; unset app/memory resolve to "" and are omitted too.
	settings := map[string]any{}
	for k := range Keys {
		val := c.v.GetString(k)
		if val == "" || (k == "server" && val == DefaultServer) {
			continue
		}
		settings[k] = val
	}
	if len(c.contexts) > 0 {
		settings["contexts"] = c.contexts
	}
	raw, err := toml.Marshal(settings)
	if err != nil {
		return err
	}
	return WriteFileAtomic(c.path, raw, 0o600)
}

func knownKeys() string {
	keys := make([]string, 0, len(Keys))
	for k := range Keys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := ""
	for i, k := range keys {
		if i > 0 {
			out += ", "
		}
		out += k
	}
	return out
}
