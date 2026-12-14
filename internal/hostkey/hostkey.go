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
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/auth"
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

// route is the way out every refusal of the store names.
const route = "join this machine with `hadron team host join --app <app>`, or set key_file in the host config (an App key with host:operate, mode 0600)"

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
	e, err := match(ctx, f, cfg, server, entries)
	if err != nil {
		return Key{}, err
	}
	if err := heldToSavedHost(cfg, e); err != nil {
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
		return nil, exitcode.Newf(exitcode.AuthRequired, "%s and this machine stores none; %s", noKey, route)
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

// match takes the one stored entry for server and cfg's App.
func match(ctx context.Context, f *cmdutil.Factory, cfg *hostpoller.Config, server string, entries []hostcred.Entry) (hostcred.Entry, error) {
	here := []hostcred.Entry{}
	for _, e := range entries {
		if strings.EqualFold(auth.Host(e.Server), auth.Host(server)) {
			here = append(here, e)
		}
	}
	refuse := func(format string, args ...any) (hostcred.Entry, error) {
		return hostcred.Entry{}, exitcode.Newf(exitcode.AuthRequired, noKey+" and "+format+"; "+route, args...)
	}
	if len(here) == 0 {
		return refuse("this machine stores no host credential for %s", output.SafeCell(auth.Host(server)))
	}
	found := []hostcred.Entry{}
	app := strings.TrimSpace(cfg.App)
	if cmdutil.IsAppID(app) {
		found = entriesOf(here, app)
	} else {
		urn, err := cmdutil.CanonicalAppRef("app in the host config", app)
		if err != nil {
			return hostcred.Entry{}, err
		}
		// The store keeps App ids only, so each key of this server says which App it is for.
		var failed error
		for _, e := range here {
			is, err := keyIsFor(ctx, f, e, urn)
			if err != nil {
				failed = err
				continue
			}
			if is {
				found = append(found, e)
			}
		}
		if len(found) == 0 && failed != nil {
			return hostcred.Entry{}, failed
		}
		// A second entry for the matched App id (the server spelled two ways) makes it several, whether or
		// not its key could be asked.
		if len(found) > 0 {
			found = entriesOf(here, found[0].AppID)
		}
	}
	switch len(found) {
	case 0:
		return refuse("no stored credential for %s is for the config's App", output.SafeCell(auth.Host(server)))
	case 1:
		return found[0], nil
	}
	ids := make([]string, 0, len(found))
	for _, e := range found {
		ids = append(ids, output.SafeCell(e.HostID)+" at "+output.SafeCell(e.Server))
	}
	return refuse("more than one stored credential matches (hosts %s), so none is chosen", strings.Join(ids, ", "))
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
			return false, exitcode.Newf(code, "%s: asking %s which App the stored key of host %s is for failed; run again, or set app in the host config to the App's id (`hadron app get <app>` prints it)", noKey, output.SafeCell(auth.Host(e.Server)), output.SafeCell(e.HostID))
		}
	}
	if resp == nil || resp.MyApp == nil {
		return false, nil
	}
	got, err := cmdutil.CanonicalAppRef("the App's URN", resp.MyApp.Urn)
	return err == nil && got == urn, nil
}

// heldToSavedHost refuses a stored key for a host other than the one the config's state file was last registered
// as. The config itself names no host.
func heldToSavedHost(cfg *hostpoller.Config, e hostcred.Entry) error {
	state, err := hostpoller.LoadState(cfg.StateFile)
	if err != nil {
		return exitcode.Newf(exitcode.Error, "reading host state %s: %v", cfg.StateFile, err)
	}
	if saved := state.RegisteredHostID(); saved != "" && saved != e.HostID {
		return exitcode.New(exitcode.AuthRequired, fmt.Errorf("%s, and the state file %s was registered as host %s, but the stored credential for this server and App is host %s: its key would act as that host. Set key_file to host %s's key, or point state_file at a new file to run as host %s", noKey, cfg.StateFile, output.SafeCell(saved), output.SafeCell(e.HostID), output.SafeCell(saved), output.SafeCell(e.HostID)))
	}
	return nil
}
