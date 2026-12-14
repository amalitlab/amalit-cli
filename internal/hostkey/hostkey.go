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

// endpoint is a server URL as far as it names where a request goes: scheme, host, port and path. The host name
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
	return scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/")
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
		return nil, refuse("this machine stores no host credential for %s", output.SafeCell(at))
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
	found := []hostcred.Entry{}
	ids := map[string]bool{}
	var failed error
	for _, e := range here {
		is, err := keyIsFor(ctx, f, e, urn)
		if err != nil {
			failed = err
			continue
		}
		if is {
			ids[e.AppID] = true
		}
	}
	// Every entry of a confirmed App id, asked or not: a second one (the server spelled two ways) is several.
	for _, e := range here {
		if ids[e.AppID] {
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
	at := output.SafeCell(endpoint(server))
	if len(found) == 0 {
		return none, refuse("no stored credential for %s is for the config's App", at)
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
		out = append(out, output.SafeCell(e.HostID)+" at "+output.SafeCell(endpoint(e.Server)))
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

// keyIsFor asks e's server, with e's key alone, whether the key is for the App urn names. A key the server
// refuses (revoked) is for no App; a read that could not be made is an error.
func keyIsFor(ctx context.Context, f *cmdutil.Factory, e hostcred.Entry, urn string) (bool, error) {
	client, err := api.NewClient(e.Server, e.Key, f.HTTPClient, api.WithCredentialSent(f.Credentials(), api.CredentialHostKey))
	if err != nil {
		return false, err
	}
	resp, err := gen.MyApp(api.WithoutSession(ctx), client)
	if err != nil {
		switch code := exitcode.FromError(api.MapError(err)); code {
		case exitcode.AuthRequired, exitcode.Forbidden:
			return false, nil
		default:
			// Fixed text: a server message is not echoed beside a key.
			return false, exitcode.Newf(code, "%s: asking %s which App the stored key of host %s is for failed; run again, or set app in the host config to the App's id (`hadron app get <app>` prints it)", noKey, output.SafeCell(endpoint(e.Server)), output.SafeCell(e.HostID))
		}
	}
	// As `host run` with no --config checks a stored key: it answers for its entry's App.
	if resp == nil || resp.MyApp == nil || resp.MyApp.Id != e.AppID {
		return false, nil
	}
	got, err := cmdutil.CanonicalAppRef("the App's URN", resp.MyApp.Urn)
	return err == nil && got == urn, nil
}
