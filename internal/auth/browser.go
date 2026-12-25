package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/urlsec"
)

// loginTimeout bounds the whole browser dance. 15 minutes is a CLI engineering
// choice, not a contract value: first passkey enrolment on a #1897 server takes
// two inbox round trips plus a registration ceremony inside one login, which 5
// minutes did not reliably hold (cli#875). It is an upper bound only. If the
// server's pending-flow lifetime is shorter, this drops to match, because
// waiting past the point the server can still issue a code only delays the
// Cancelled message.
//
// A var only so a test can shorten it to prove the internal deadline fires
// (cli#1624); nothing else assigns it, and TestLoginTimeoutIsFifteenMinuteUpperBound
// pins the shipped value.
var loginTimeout = 15 * time.Minute

// accountScope is the OAuth scope the CLI requests (cor:aut:010:02). The CLI
// drives the GraphQL data API, which refuses a key carrying `mcp` alone, so
// `account` is the only scope that yields a usable credential. There is
// deliberately no fallback to `mcp`: that would store a key the CLI cannot
// use (#658).
const accountScope = "account"

// withTokenHint is the remedy when the server cannot issue an `account` key
// through the browser flow: a portal token is unscoped (cor:aut:010:02 rule 3).
const withTokenHint = "sign in with a portal token instead: echo $TOKEN | amalit auth login --with-token"

// BrowserStrategy signs in via authorization-code + PKCE with a
// loopback redirect: discover endpoints, bind 127.0.0.1:<port>,
// register a one-shot public client for that exact redirect URI,
// send the user to the consent screen, exchange the code.
type BrowserStrategy struct{}

func (BrowserStrategy) Name() string { return "browser" }

func (BrowserStrategy) Login(ctx context.Context, opts LoginOptions) (*Token, error) {
	loginProvider, err := loginProviderParam(opts.LoginProvider)
	if err != nil {
		return nil, err
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	openBrowser := opts.OpenBrowser
	if openBrowser == nil {
		openBrowser = func(target string) error {
			if err := browserUnavailable(runtime.GOOS); err != nil {
				return err
			}
			return OpenInBrowser(target)
		}
	}

	readCode := opts.ReadCode
	if readCode == nil {
		readCode = pasteReader(opts.IO)
	}
	// A code can be pasted only where something reads it: an injected reader,
	// or a terminal on standard input. Without one, code entry refuses at once
	// instead of hanging until the login timeout.
	canReadCode := opts.ReadCode != nil || opts.IO.IsInputTerminal()
	if opts.CodeEntry && !canReadCode {
		return nil, errNoCodeInput()
	}

	// The limit named on timeout is the one that will actually fire: ours, or
	// a caller's earlier deadline.
	bound := loginTimeout
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < bound {
		bound = time.Until(deadline)
	}
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	meta, err := Discover(ctx, opts.ServerURL, httpClient)
	if err != nil {
		return nil, err
	}
	// Refuse before opening a browser: a server that predates `account`
	// would otherwise walk the user through consent only to bounce them.
	if err := requireAccountScope(meta.ScopesSupported, opts.ServerURL); err != nil {
		return nil, err
	}
	resource, err := DiscoverResource(ctx, opts.ServerURL, httpClient)
	if err != nil {
		return nil, err
	}

	pk, err := newPKCE()
	if err != nil {
		return nil, err
	}

	// Code-entry mode (the flag) starts no loopback listener at all: nothing
	// will be redirected, so there is nothing to wait on. The default keeps the
	// loopback redirect exactly as before.
	var loopback *loopbackServer
	var redirectURI string
	if opts.CodeEntry {
		redirectURI, err = reserveRedirectURI()
	} else {
		loopback, err = startLoopback(pk.State)
		if err == nil {
			defer func() { _ = loopback.Close() }()
			redirectURI = loopback.RedirectURI()
		}
	}
	if err != nil {
		return nil, err
	}

	clientID, err := registerClient(ctx, httpClient, meta.RegistrationEndpoint, redirectURI)
	if err != nil {
		return nil, err
	}

	authorizeURL := func(codePage bool) string {
		params := url.Values{
			"response_type":         {"code"},
			"client_id":             {clientID},
			"redirect_uri":          {redirectURI},
			"state":                 {pk.State},
			"code_challenge":        {pk.Challenge},
			"code_challenge_method": {"S256"},
			"scope":                 {accountScope},
		}
		if resource != "" {
			params.Set("resource", resource)
		}
		if loginProvider != "" {
			params.Set("login_provider", loginProvider)
		}
		if codePage {
			params.Set(codeDeliveryParam, codeDeliveryPage)
		}
		return meta.AuthorizationEndpoint + "?" + params.Encode()
	}
	promptForCode := func() {
		fmt.Fprintf(opts.IO.ErrOut, "Open this address in a browser, on any device, and sign in:\n  %s\n", authorizeURL(true))
		fmt.Fprint(opts.IO.ErrOut, "Then paste the code the page shows (it is not shown as you type): ")
	}

	if opts.CodeEntry {
		promptForCode()
		code, err := waitForCode(ctx, readCode, bound)
		if err != nil {
			return nil, err
		}
		return exchangeEnteredCode(ctx, httpClient, meta.TokenEndpoint, clientID, code, pk.Verifier, redirectURI, resource)
	}

	fmt.Fprintln(opts.IO.ErrOut, "Opening your browser to sign in to Hadron...")
	defaultURL := authorizeURL(false)
	// refusalEnds: in the fallback below the paste is the way in, so a refused
	// code ends the login. With a browser open the redirect may still arrive,
	// so a refused paste is only reported.
	refusalEnds := false
	if err := openBrowser(defaultURL); err != nil {
		fmt.Fprintf(opts.IO.ErrOut, "(could not open browser automatically: %v)\n", err)
		// No browser here, so take the code by hand, chosen on this side (the
		// server never infers it). Only the code-entry address is printed: the
		// default one would send the code to a loopback address nobody can
		// reach. The loopback listener stays up for a forwarded port.
		if !canReadCode {
			return nil, errNoCodeInput()
		}
		promptForCode()
		refusalEnds = true
	} else {
		fmt.Fprintf(opts.IO.ErrOut, "If the browser doesn't open, visit:\n  %s\n", defaultURL)
		if canReadCode {
			fmt.Fprintln(opts.IO.ErrOut, "If you were given a code instead, paste it here (it is not shown as you type):")
		}
	}

	// A code pasted while the redirect is awaited completes the login too,
	// whichever comes first (cor:aut:030:01: the client always accepts a
	// pasted code). The reader stops when ctx ends, which Login's return
	// causes, and leaves the terminal as it found it.
	var pasted chan pasteResult
	startReader := func() {}
	if canReadCode {
		pasted = make(chan pasteResult, 1)
		readCtx, stopReading := context.WithCancel(ctx)
		var readers sync.WaitGroup
		startReader = func() {
			readers.Add(1)
			go func() {
				defer readers.Done()
				c, err := readCode(readCtx)
				pasted <- pasteResult{code: c, err: err}
			}()
		}
		startReader()
		// Whatever way this returns (a token, an error, Ctrl+C), stop the
		// reader and wait for it, so the terminal's echo is back before the
		// process can exit.
		defer func() {
			stopReading()
			readers.Wait()
		}()
	}
	for {
		select {
		case res := <-loopback.results:
			if errors.Is(res.err, errInvalidScope) {
				return nil, exitcode.Newf(exitcode.Error,
					"%s refused the %q OAuth scope (%v); the CLI needs a server that issues %q keys (hadron-server#1261) — %s",
					opts.ServerURL, accountScope, res.err, accountScope, withTokenHint)
			}
			if res.err != nil {
				return nil, res.err
			}
			return exchangeCode(ctx, httpClient, meta.TokenEndpoint, clientID, res.code, pk.Verifier, redirectURI, resource)
		case p := <-pasted:
			if p.err != nil {
				continue // a failed read does not end the wait for the redirect
			}
			code := cleanCode(p.code)
			if code == "" {
				startReader() // an empty line is not a code: keep reading
				continue
			}
			tok, err := exchangeEnteredCode(ctx, httpClient, meta.TokenEndpoint, clientID, code, pk.Verifier, redirectURI, resource)
			if err != nil && !refusalEnds && isCodeRefusal(err) {
				fmt.Fprintf(opts.IO.ErrOut, "note: %s; still waiting for the browser sign-in to finish\n", codeRefusedReason)
				startReader() // the next try is read without echo too
				continue
			}
			return tok, err
		case <-ctx.Done():
			return nil, ctxDoneError(ctx, bound)
		}
	}
}

type pasteResult struct {
	code string
	err  error
}

// loginProviderParam returns the provider hint sent to /oauth/authorize.
// No --provider sends nothing, and the server signs in with its first
// configured provider (hadron-server#7200). A named provider is always sent,
// GitHub included (#4108): a server that does not offer it refuses with 503
// rather than signing the user in with one they did not name. Credentials
// stay on the server; this value only chooses which first-party login route
// performs the browser hop.
func loginProviderParam(provider string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "":
		return "", nil
	case "github":
		return "github", nil
	case "google":
		return "google", nil
	default:
		return "", exitcode.Newf(exitcode.Usage, "unsupported login provider %q (choose github or google)", provider)
	}
}

// exchangeEnteredCode is exchangeCode for a code a person pasted. The server
// refuses a wrong, expired, used, exhausted or mismatched code with the same
// invalid_grant, and the CLI answers all of them with the one fixed line: it
// never repeats the code and counts nothing itself (the limit is the server's).
func exchangeEnteredCode(ctx context.Context, httpClient *http.Client, tokenEndpoint, clientID, code, verifier, redirectURI, resource string) (*Token, error) {
	tok, err := exchangeCodeWith(ctx, httpClient, tokenEndpoint, clientID, code, verifier, redirectURI, resource, true)
	if errors.Is(err, errCodeRefused) {
		return nil, exitcode.Newf(exitcode.Error, "%s", codeRefusal)
	}
	return tok, err
}

func exchangeCode(ctx context.Context, httpClient *http.Client, tokenEndpoint, clientID, code, verifier, redirectURI, resource string) (*Token, error) {
	return exchangeCodeWith(ctx, httpClient, tokenEndpoint, clientID, code, verifier, redirectURI, resource, false)
}

func exchangeCodeWith(ctx context.Context, httpClient *http.Client, tokenEndpoint, clientID, code, verifier, redirectURI, resource string, entered bool) (*Token, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	}
	if resource != "" {
		form.Set("resource", resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, urlsec.RedactErr(err, tokenEndpoint)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, exitcode.Newf(exitcode.Error, "token exchange failed: %v", urlsec.RedactErr(err, tokenEndpoint))
	}
	defer resp.Body.Close()
	// Any other 2xx may carry a key, so it is refused before the body is read,
	// let alone classified or echoed: a slow or endless body cannot delay the
	// hint (cli#3929).
	if resp.StatusCode != http.StatusOK && isSuccess(resp.StatusCode) {
		return nil, unusableToken(resp.StatusCode)
	}
	body, oversized, rerr := api.ReadBoundedBody(resp.Body)
	if rerr != nil || oversized {
		// Never classify or echo a partial or oversized body (cli#3882).
		return nil, tokenBodyFailure(resp.StatusCode, rerr)
	}
	if resp.StatusCode != http.StatusOK {
		if limited := tokenRateLimit(resp.StatusCode, resp.Header, body); limited != nil {
			return nil, limited
		}
		if fault := api.PlainHTTPInternalFault(resp.Header, body); fault != nil {
			return nil, fault
		}
		if entered && resp.StatusCode == http.StatusBadRequest && isInvalidGrant(body) {
			return nil, errCodeRefused
		}
		return nil, exitcode.Newf(exitcode.Error, "token exchange returned HTTP %d: %s", resp.StatusCode, echoedBody(body))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		// Raw, because presence is the whole question: an omitted scope
		// means "as requested" (RFC 6749 §5.1), while a present "" or null
		// is not a grant of `account`. A *string would decode null as nil,
		// indistinguishable from omitted.
		Scope json.RawMessage `json:"scope"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return nil, unusableToken(resp.StatusCode)
	}
	// RFC 6749 §5.1: an omitted scope means the grant equals the request.
	// A present one that is not a string naming `account` — "", null, or a
	// non-string included — is not a key the data API accepts, so it is not
	// handed back to be stored.
	if out.Scope != nil && !grantsAccount(out.Scope) {
		return nil, exitcode.Newf(exitcode.Error,
			"the server granted OAuth scope %s, not %q — refusing to store a key the CLI cannot use (the issued key was not stored; revoke it on the portal's API keys page); %s",
			// Redact before bounding: a cut could leave most of a key.
			echoedBody([]byte(redactedScope(out.Scope, out.AccessToken))),
			accountScope, withTokenHint)
	}
	return &Token{AccessToken: out.AccessToken}, nil
}

// redactedScope is the granted scope as JSON text with the issued key removed.
// The key is matched in the DECODED strings, never in the raw text: a JSON
// escape (\u0068dr_...) spells the same key differently on the wire.
func redactedScope(raw json.RawMessage, key string) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		// Cannot happen for a body that parsed; never fall back to the raw text.
		return "(unreadable)"
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(redactStrings(v, key)) != nil {
		return "(unreadable)"
	}
	return out.String()
}

func redactStrings(v any, key string) any {
	switch t := v.(type) {
	case string:
		return api.RedactSecretText(t, []string{key})
	case []any:
		for i := range t {
			t[i] = redactStrings(t[i], key)
		}
	case map[string]any:
		red := make(map[string]any, len(t))
		for k, e := range t {
			red[api.RedactSecretText(k, []string{key})] = redactStrings(e, key)
		}
		return red
	}
	return v
}

// grantsAccount reports whether a PRESENT token-response scope is a JSON
// string whose space-delimited values include `account`. A non-string fails
// to decode; null decodes as "", which names nothing — both are refused.
// The delimiter is the single space of RFC 6749 §3.3, not any whitespace: a
// tab or newline is not a legal scope-token character, so "mcp\taccount" is
// one malformed token rather than a grant of `account`.
func grantsAccount(raw json.RawMessage) bool {
	var granted string
	if json.Unmarshal(raw, &granted) != nil {
		return false
	}
	return slices.Contains(strings.Split(granted, " "), accountScope)
}

// requireAccountScope refuses a server whose discovery metadata lists its
// supported OAuth scopes without `account`. An ABSENT list (nil) is not a
// refusal: scopes_supported is optional (RFC 8414), and the authorize step
// still reports an unsupported scope as invalid_scope. A present empty list
// is a server offering nothing, and is refused.
func requireAccountScope(supported []string, serverURL string) error {
	if supported == nil || slices.Contains(supported, accountScope) {
		return nil
	}
	advertised := echoedBody([]byte(strings.Join(supported, ", ")))
	if advertised == "" {
		advertised = "none"
	}
	return exitcode.Newf(exitcode.Error,
		"%s does not offer the %q OAuth scope (it advertises: %s); the CLI needs a server that issues %q keys (hadron-server#1261) — %s",
		serverURL, accountScope, advertised, accountScope, withTokenHint)
}

// browserUnavailable says why no browser can be opened on this host, or nil when one can (cli#4498). xdg-open's
// Start() succeeds as soon as it is launched, and it can exit 0 on a host with no display, so the failure never
// shows; the environment decides instead. macOS and Windows always have an opener (over SSH too: it is theirs to
// run). Elsewhere a browser can open when BROWSER names one (xdg-open honours it: a WSL bridge, a terminal browser)
// or when DISPLAY or WAYLAND_DISPLAY is set. A forwarded display (ssh -X) counts: the browser runs on this host and
// the loopback redirect reaches it, so the display decides before SSH does, and a stale SSH variable on a desktop
// session changes nothing. With none of them there is nothing to open and the loopback redirect cannot be completed
// from another machine, so the open failure takes the code-entry path, chosen on this side (cor:aut:030:01: the
// server never infers it).
func browserUnavailable(goos string) error {
	if goos == "darwin" || goos == "windows" {
		return nil
	}
	if os.Getenv("BROWSER") != "" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil
	}
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return errors.New("no display in this SSH session (DISPLAY and WAYLAND_DISPLAY are not set; ssh -X or -Y forwards one)")
	}
	return errors.New("no display (DISPLAY and WAYLAND_DISPLAY are not set)")
}

// OpenInBrowser launches the platform's URL opener. The target is passed as
// argv (never via a shell), but a leading '-' would still be parsed as a flag
// by `open`, so it is rejected outright and, on darwin, an explicit `--`
// end-of-options separator is used as belt-and-suspenders. Callers that route
// through Discover have already scheme/host-validated the URL (#120); this guard
// keeps the opener safe for any other caller too.
func OpenInBrowser(target string) error {
	if strings.HasPrefix(target, "-") {
		return fmt.Errorf("refusing to open a URL beginning with '-': %q", target)
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "--", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	default:
		return exec.Command("xdg-open", target).Start()
	}
}

// isInvalidGrant reports whether a token-endpoint body is the OAuth
// invalid_grant error (RFC 6749 §5.2).
func isInvalidGrant(body []byte) bool {
	var e struct {
		Error string `json:"error"`
	}
	return json.Unmarshal(body, &e) == nil && e.Error == "invalid_grant"
}

// maybeIssuedHint follows every success status that yielded no usable token:
// the server may have issued a key that was never read (cli#3896, cli#3929).
const maybeIssuedHint = "; a key may have been issued and was not stored: if so, revoke it on the portal's API keys page"

func isSuccess(status int) bool { return status >= 200 && status < 300 }

// unusableToken is the error for a success response, read whole, that is not a
// usable token. Nothing from the body is printed: it may hold the key.
func unusableToken(status int) error {
	return exitcode.Newf(exitcode.Error, "token response could not be used: HTTP %d%s", status, maybeIssuedHint)
}

// tokenBodyFailure is the error for a token-endpoint body that could not be
// read whole (cli#3882).
func tokenBodyFailure(status int, rerr error) error {
	ok := status == http.StatusOK // any other 2xx is refused before its body is read
	msg := unusableBody("token exchange", "token response", status, ok, rerr)
	if ok {
		msg += maybeIssuedHint
	}
	return exitcode.Newf(exitcode.Error, "%s", msg)
}
