// Package hostkey finds the key a command running from a host file (--config) sends: the file's key_file, or,
// when the file names none, the credential `team host join` stored (hadron-cli#3781). One resolution, shared by
// every --config caller.
//
// Never HADRON_TOKEN, the token store or an environment variable: those are the holder's own credential, which
// the launched agents bind on (cor:agt:070:04).
//
// From the store it takes exactly one entry: the config's server, its App and, where the saved state names one,
// that host. The server takes the host from the key, so any other entry would act as another host. No error
// here carries a key.
package hostkey

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// Key is a --config command's credential.
type Key struct {
	Value string
	// Server is where the key is sent: the file's server (else the CLI's usual one) for a key_file, and the URL
	// the key was issued at for a stored one.
	Server string
	// Scrub is every key to keep out of a child's environment: this one and, when it came from the store, every
	// stored key, as `host run` with no --config scrubs them.
	Scrub []string
	// Stored is the store entry the key came from, nil for a key_file.
	Stored *hostcred.Entry
}

const noKey = "no host key: the host config names no key_file"

// recoveryHint is the way out every refusal of the store names.
const recoveryHint = "join this machine with `hadron team host join --app <app>`, or set key_file in the host config (an App key with host:operate, mode 0600)"

// Resolve returns cfg's key and where to send it. An explicit key_file wins, and one that cannot be read is
// refused: it never falls back to the store.
func Resolve(ctx context.Context, f *cmdutil.Factory, cfg *hostpoller.Config) (Key, error) {
	if cfg.KeyFile != "" {
		key, err := cfg.ReadHostKey()
		if err != nil {
			return Key{}, exitcode.New(exitcode.AuthRequired, err)
		}
		server, err := configServer(f, cfg)
		if err != nil {
			return Key{}, err
		}
		return Key{Value: key, Server: server, Scrub: []string{key}}, nil
	}
	server, err := configServer(f, cfg)
	if err != nil {
		return Key{}, err
	}
	entries, err := load()
	if err != nil {
		return Key{}, err
	}
	found, err := ofApp(ctx, f, cfg, server, entries)
	if err != nil {
		return Key{}, err
	}
	e, err := choose(cfg, server, found)
	if err != nil {
		return Key{}, err
	}
	return Key{Value: e.Key, Server: e.Server, Scrub: append([]string{e.Key}, hostcred.Keys(entries)...), Stored: &e}, nil
}

// ScrubKeys is the keys to keep out of the environment of a child that resolves its own key: no server call, and
// no choice of entry. An error is a command that has no key at all.
func ScrubKeys(cfg *hostpoller.Config) ([]string, error) {
	if cfg.KeyFile != "" {
		key, err := cfg.ReadHostKey()
		if err != nil {
			return nil, err
		}
		return []string{key}, nil
	}
	entries, err := load()
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, exitcode.Newf(exitcode.AuthRequired, "%s and this machine stores none; %s", noKey, recoveryHint)
	}
	return hostcred.Keys(entries), nil
}

// Scrubbed is environ with the named credential variables and every one of keys dropped: a child's environment.
func Scrubbed(environ, keys []string) []string {
	out := hostpoller.ScrubbedEnv(environ, "")
	for _, k := range keys {
		out = hostpoller.ScrubbedEnv(out, k)
	}
	return out
}

func configServer(f *cmdutil.Factory, cfg *hostpoller.Config) (string, error) {
	if cfg.Server != "" {
		return cfg.Server, nil
	}
	return f.Server()
}

func load() ([]hostcred.Entry, error) {
	entries, err := hostcred.Load()
	if err != nil {
		// The store's own refusal names the file and the fix; it never holds a key.
		return nil, exitcode.New(exitcode.AuthRequired, err)
	}
	return entries, nil
}

func refuse(format string, args ...any) error {
	return exitcode.Newf(exitcode.AuthRequired, noKey+" and "+format+"; "+recoveryHint, args...)
}

// endpoint is a server URL as far as it names where a request goes: scheme, host, port, path and query. The host name
// and the scheme ignore case, a default port and a trailing slash say nothing, and userinfo is left out.
func endpoint(server string) string {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || u.Host == "" {
		return strings.TrimRight(server, "/")
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	switch scheme {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	}
	query := ""
	if u.RawQuery != "" || u.ForceQuery {
		query = "?" + u.RawQuery
	}
	return scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/") + query
}

// SameEndpoint says two server URLs name one place a request goes.
func SameEndpoint(a, b string) bool { return endpoint(a) == endpoint(b) }

// shown is server as a message names it: no userinfo, and no query or fragment, either of which can carry a
// secret.
func shown(server string) string {
	u, err := url.Parse(strings.TrimSpace(server))
	if err != nil || u.Host == "" {
		return "(a server URL that cannot be read)"
	}
	out := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.EscapedPath(), "/")
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		out += " (with a query or fragment)"
	}
	return output.SafeCell(out)
}

// ofApp is the stored entries for server and cfg's App.
func ofApp(ctx context.Context, f *cmdutil.Factory, cfg *hostpoller.Config, server string, entries []hostcred.Entry) ([]hostcred.Entry, error) {
	at := endpoint(server)
	here := []hostcred.Entry{}
	for _, e := range entries {
		if endpoint(e.Server) == at {
			here = append(here, e)
		}
	}
	if len(here) == 0 {
		return nil, refuse("this machine stores no host credential for %s", shown(server))
	}
	app := strings.TrimSpace(cfg.App)
	if cmdutil.IsAppID(app) {
		return entriesOf(here, app), nil
	}
	urn, err := cmdutil.CanonicalAppRef("app in the host config", app)
	if err != nil {
		return nil, err
	}
	// The store keeps App ids only, so each key of this server says which App it is for.
	confirmed := map[string]bool{} // App ids some key confirmed for urn
	answers := make([]probe, len(here))
	var failed error
	for i, e := range here {
		if answers[i], err = keyIsFor(ctx, f, e, urn); err != nil {
			failed = err
		}
		if answers[i] == isThisApp {
			confirmed[e.AppID] = true
		}
	}
	// A key that answered as another App is out. One that could not say stays beside a confirmed sibling (the
	// server spelled two ways), so that two entries are still several.
	found := []hostcred.Entry{}
	for i, e := range here {
		if confirmed[e.AppID] && answers[i] != isAnotherApp {
			found = append(found, e)
		}
	}
	if len(found) == 0 && failed != nil {
		return nil, failed
	}
	return found, nil
}

// choose takes the one entry of found: the saved state's host where it names one (the config names no host).
func choose(cfg *hostpoller.Config, server string, found []hostcred.Entry) (hostcred.Entry, error) {
	none := hostcred.Entry{}
	if len(found) == 0 {
		return none, refuse("no stored credential for %s is for the config's App", shown(server))
	}
	state, err := hostpoller.LoadState(cfg.StateFile)
	if err != nil {
		return none, exitcode.Newf(exitcode.Error, "reading host state %s: %v", cfg.StateFile, err)
	}
	if saved := state.RegisteredHostID(); saved != "" {
		held := []hostcred.Entry{}
		for _, e := range found {
			if e.HostID == saved {
				held = append(held, e)
			}
		}
		if len(held) == 0 {
			saved = output.SafeCell(saved)
			return none, exitcode.New(exitcode.AuthRequired, fmt.Errorf("%s, and the state file %s was registered as host %s, but the stored credential for this server and App is host %s: its key would act as that host. Set key_file to host %s's key, or point state_file at a new file to run as the stored host", noKey, cfg.StateFile, saved, hostsOf(found), saved))
		}
		found = held
	}
	if len(found) > 1 {
		return none, refuse("more than one stored credential matches (hosts %s), so none is chosen", hostsOf(found))
	}
	return found[0], nil
}

func hostsOf(entries []hostcred.Entry) string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, output.SafeCell(e.HostID)+" at "+shown(e.Server))
	}
	return strings.Join(out, ", ")
}

// entriesOf is the entries whose App id is app.
func entriesOf(entries []hostcred.Entry, app string) []hostcred.Entry {
	out := []hostcred.Entry{}
	for _, e := range entries {
		if e.AppID == app {
			out = append(out, e)
		}
	}
	return out
}

// probe is what one stored key answered about the App a URN names.
type probe int

const (
	cannotSay probe = iota // refused or unreachable
	isThisApp
	isAnotherApp
)

// keyIsFor asks e's server, with e's key alone, whether the key is for the App urn names. A key the server
// refuses (revoked) cannot say; a read that could not be made is an error too.
func keyIsFor(ctx context.Context, f *cmdutil.Factory, e hostcred.Entry, urn string) (probe, error) {
	// Checked here because the client's own refusal prints the whole URL.
	if api.RequireSecureURL(e.Server, e.Key) != nil {
		return cannotSay, exitcode.Newf(exitcode.Usage, "%s: refusing to send the stored key of host %s to %s, which is not https; use https, or set %s=1 for a trusted local/self-hosted server", noKey, output.SafeCell(e.HostID), shown(e.Server), api.EnvAllowHTTP)
	}
	client, err := api.NewClient(e.Server, e.Key, f.HTTPClient, api.WithCredentialSent(f.Credentials(), api.CredentialHostKey))
	if err != nil {
		return cannotSay, err
	}
	resp, err := gen.MyApp(api.WithoutSession(ctx), client)
	if err != nil {
		switch code := exitcode.FromError(api.MapError(err)); code {
		case exitcode.AuthRequired, exitcode.Forbidden:
			return cannotSay, nil
		default:
			// Fixed text: a server message is not echoed beside a key.
			return cannotSay, exitcode.Newf(code, "%s: asking %s which App the stored key of host %s is for failed; run again, or set app in the host config to the App's id (`hadron app get <app>` prints it)", noKey, shown(e.Server), output.SafeCell(e.HostID))
		}
	}
	// As `host run` with no --config checks a stored key: it answers for its entry's App.
	if resp == nil || resp.MyApp == nil || resp.MyApp.Id != e.AppID {
		return isAnotherApp, nil
	}
	got, err := cmdutil.CanonicalAppRef("the App's URN", resp.MyApp.Urn)
	if err != nil || got != urn {
		return isAnotherApp, nil
	}
	return isThisApp, nil
}
