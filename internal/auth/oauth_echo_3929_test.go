package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

const (
	unusableHint3929 = "; a key may have been issued and was not stored: if so, revoke it on the portal's API keys page"
	// hostile3929 carries what a misbehaving server could put in a value: an
	// escape sequence, a line of its own, a bidi override, and far too much.
	hostile3929 = "denied\x1b[31m\r\nhadron: signed in\u202e\u009b " + "\u2028"
)

func long3929() string { return hostile3929 + strings.Repeat("é", 4000) + "TAIL" }

// echoOf3929 is what a message quotes between its fixed prefix and suffix.
func echoOf3929(t *testing.T, msg, prefix, suffix string) string {
	t.Helper()
	_, rest, ok := strings.Cut(msg, prefix)
	if !ok {
		t.Fatalf("want %q in the message, got %.100q", prefix, msg)
	}
	if suffix == "" {
		return rest
	}
	i := strings.Index(rest, suffix)
	if i < 0 {
		t.Fatalf("want %q after the echo, got %.100q", suffix, rest)
	}
	return rest[:i]
}

// bounded3929 pins the bound itself: exactly 256 runes, the last one the
// ellipsis, valid UTF-8 (the cut falls between multibyte runes, not inside one).
func bounded3929(t *testing.T, echo string) {
	t.Helper()
	if !utf8.ValidString(echo) {
		t.Errorf("the echo is not valid UTF-8: %.60q", echo)
	}
	if n := utf8.RuneCountInString(echo); n != 256 || !strings.HasSuffix(echo, "…") {
		t.Errorf("echo is %d runes, want 256 ending in an ellipsis", n)
	}
}

// oneLine3929 fails when anything a terminal would act on is left in msg, or a
// server value was not cut.
func oneLine3929(t *testing.T, msg string) {
	t.Helper()
	if i := strings.IndexFunc(msg, output.Neutralised); i >= 0 {
		t.Errorf("a control or format character survived at %d: %.80q", i, msg[i:])
	}
	if strings.Contains(msg, "TAIL") || !strings.Contains(msg, "…") {
		t.Errorf("the server's value was not bounded: %d runes", utf8.RuneCountInString(msg))
	}
}

func tokenAnswers3929(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Every 2xx that does not yield a usable token may have minted a key: the
// status, the revoke hint and nothing from the body (cli#3929 F2 and the
// unread 200).
func TestUnusableSuccessTokenResponse3929(t *testing.T) {
	key := "hdr_user_" + strings.Repeat("k", 64)
	withKey := `{"access_token":"` + key + `","scope":"account"}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"201 with a key", 201, withKey},
		{"202 with a key", 202, withKey},
		{"299 with a key", 299, withKey},
		{"204 empty", 204, ""},
		// Read as a success before anything classifies the body.
		{"201 shaped like a server fault", 201, fault3882},
		{"200 not JSON", 200, "access_token=" + key},
		{"200 without access_token", 200, `{"token":"` + key + `"}`},
		{"200 with an empty access_token", 200, `{"access_token":""}`},
		{"200 with a non-string access_token", 200, `{"access_token":["` + key + `"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, entered := range []bool{false, true} {
				srv := tokenAnswers3929(t, tc.status, tc.body)
				tok, err := exchangeCodeWith(t.Context(), srv.Client(), srv.URL, "cid", "code", "ver", "http://127.0.0.1:2/cb", "", entered)
				if err == nil || tok != nil {
					t.Fatalf("got %v, %v; want a refusal and no token", tok, err)
				}
				want := "token response could not be used: HTTP " + strconv.Itoa(tc.status) + unusableHint3929
				if err.Error() != want {
					t.Errorf("got  %s\nwant %s", err, want)
				}
				if _, isFault := api.InternalFaultOf(err); isFault {
					t.Error("a success body was classified as a fault")
				}
				if code := exitcode.FromError(err); code != exitcode.Error {
					t.Errorf("exit code %d, want %d", code, exitcode.Error)
				}
			}
		})
	}
}

// A 2xx other than 200 is refused before its body is read: a slow, endless or
// cut-off body cannot delay the hint, and nothing in it is ever looked at.
func TestOtherSuccessIsRefusedBeforeTheBodyIsRead3929(t *testing.T) {
	for _, status := range []int{201, 202, 299} {
		read := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "5000") // promises more than is sent
			w.WriteHeader(status)
			_, _ = w.Write([]byte(fault3882))
			w.(http.Flusher).Flush()
			select { // hold the rest back until the client has answered
			case <-r.Context().Done():
			case <-read:
			}
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(read) }) // runs first: lets a stuck handler go
		done := make(chan error, 1)
		go func() { done <- exchange3896(srv) }()
		select {
		case err := <-done:
			want := "token response could not be used: HTTP " + strconv.Itoa(status) + unusableHint3929
			if err == nil || err.Error() != want {
				t.Errorf("HTTP %d: got %v\nwant %s", status, err, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("HTTP %d: the answer waited for the body", status)
		}
	}
}

// An oversized or cut-off 200 still names the status and carries the hint.
func TestUnreadOKTokenResponseHint3929(t *testing.T) {
	for mode, note := range map[string]string{
		"oversized": "(response body too large to show)",
		"truncated": "(the response body could not be read)",
	} {
		t.Run(mode, func(t *testing.T) {
			err := exchange3896(endpoint3882(t, http.StatusOK, mode))
			want := "token response could not be used: HTTP 200 " + note + unusableHint3929
			if err == nil || err.Error() != want {
				t.Errorf("got  %v\nwant %s", err, want)
			}
		})
	}
}

// The granted scope is the server's raw JSON: one short line, and never the
// key that came with it (cli#3929 F1).
func TestRefusedScopeIsOneShortLine3929(t *testing.T) {
	const key = "hdr_user_secretsecretsecretsecret"
	refuse := func(t *testing.T, scope string) string {
		t.Helper()
		srv := tokenAnswers3929(t, 200, `{"access_token":"`+key+`","scope":`+scope+`}`)
		err := exchange3896(srv)
		if err == nil {
			t.Fatal("a scope without account must be refused")
		}
		msg := err.Error()
		if !strings.Contains(msg, "the issued key was not stored; revoke it on the portal's API keys page") {
			t.Errorf("the revoke sentence is gone: %q", msg)
		}
		// "secretsecret" is the key's tail: a spelling that is not the key
		// itself (a JSON escape for its first letter) still carries it.
		if strings.Contains(msg, key) || strings.Contains(msg, "secretsecret") {
			t.Errorf("the key was printed: %q", msg)
		}
		return msg
	}
	t.Run("long, multi-line", func(t *testing.T) {
		// Newlines between JSON tokens are structural; U+202E and U+2028 sit
		// raw inside the string.
		msg := refuse(t, "[\"mcp\",\n\r\n\"\u202e\u2028"+strings.Repeat("é", 4000)+"TAIL\"]")
		oneLine3929(t, msg)
		bounded3929(t, echoOf3929(t, msg, "the server granted OAuth scope ", `, not "account"`))
		if !strings.Contains(msg, `granted OAuth scope ["mcp",`) {
			t.Errorf("the start of the scope is gone: %.120q", msg)
		}
	})
	t.Run("repeats the key", func(t *testing.T) { refuse(t, `"mcp `+key+`"`) })
	t.Run("repeats the key as JSON escapes", func(t *testing.T) {
		// "h" as \u0068 and "_" as \u005f: the wire spelling differs, the key is the same.
		refuse(t, `"mcp \u0068dr_user_secretsecretsecretsecret \u0068dr\u005fuser_secretsecretsecretsecret"`)
		refuse(t, `{"k":["\u0068dr_user_secretsecretsecretsecret"]}`)
		refuse(t, `{"\u0068dr_user_secretsecretsecretsecret":1}`)
		refuse(t, `{"`+key+`":1}`)
	})
	t.Run("repeats the key across the cut", func(t *testing.T) {
		// The key starts inside the bound and ends outside it: redacting after
		// cutting would leave its first runes.
		msg := refuse(t, `"`+strings.Repeat("m", 245)+key+`"`)
		if strings.Contains(msg, "hdr_") {
			t.Errorf("the start of the key survived the cut: %.300q", msg)
		}
	})
	t.Run("a scope at the bound is not cut", func(t *testing.T) {
		raw := `"` + strings.Repeat("é", 254) + `"` // 256 runes with the quotes
		msg := refuse(t, raw)
		if echo := echoOf3929(t, msg, "the server granted OAuth scope ", `, not "account"`); echo != raw {
			t.Errorf("a value of exactly 256 runes was changed: %d runes", utf8.RuneCountInString(echo))
		}
	})
}

// error_description, and the raw error code when there is none, reach the
// terminal from the redirect (cli#3929 F3).
func TestRedirectErrorIsOneShortLine3929(t *testing.T) {
	for _, tc := range []struct {
		name     string
		query    url.Values
		code     int
		scope    bool
		mentions string
		prefix   string
	}{
		{"denied description", url.Values{"error": {"access_denied"}, "error_description": {long3929()}},
			exitcode.Cancelled, false, "authorization denied: denied", "authorization denied: "},
		{"invalid_scope description", url.Values{"error": {"invalid_scope"}, "error_description": {long3929()}},
			exitcode.Error, true, "invalid_scope: denied", "invalid_scope: "},
		{"error code alone", url.Values{"error": {long3929()}},
			exitcode.Cancelled, false, "authorization denied: denied", "authorization denied: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ls := &loopbackServer{results: make(chan callbackResult, 1), state: "s"}
			tc.query.Set("state", "s")
			page := httptest.NewRecorder()
			ls.handle(page, httptest.NewRequest(http.MethodGet, "/callback?"+tc.query.Encode(), nil))
			var res callbackResult
			select {
			case res = <-ls.results:
			case <-time.After(5 * time.Second):
				t.Fatal("no result was delivered")
			}
			if res.err == nil {
				t.Fatal("an error redirect must fail")
			}
			msg := res.err.Error()
			oneLine3929(t, msg)
			if !strings.HasPrefix(msg, tc.mentions) {
				t.Errorf("got %.120q, want it to start %q", msg, tc.mentions)
			}
			bounded3929(t, echoOf3929(t, msg, tc.prefix, ""))
			if got := errors.Is(res.err, errInvalidScope); got != tc.scope {
				t.Errorf("errors.Is(errInvalidScope) = %v, want %v", got, tc.scope)
			}
			if got := exitcode.FromError(res.err); got != tc.code {
				t.Errorf("exit code %d, want %d", got, tc.code)
			}
			if body := page.Body.String(); strings.Contains(body, "TAIL") || !strings.Contains(body, "denied") {
				t.Errorf("the browser page must carry the bounded value: %.200q", body)
			}
		})
	}
}

// The server's scopes_supported list is quoted in the refusal before any
// browser opens (cli#3929, spec FIT addition 4).
func TestAdvertisedScopesAreOneShortLine3929(t *testing.T) {
	err := requireAccountScope([]string{"mcp", long3929()}, "https://example.invalid")
	if err == nil {
		t.Fatal("a list without account must be refused")
	}
	oneLine3929(t, err.Error())
	echo := echoOf3929(t, err.Error(), "(it advertises: ", ")")
	if !strings.HasPrefix(echo, "mcp, denied") {
		t.Errorf("the start of the list is gone: %.80q", echo)
	}
	bounded3929(t, echo)
	if !strings.Contains(err.Error(), "(it advertises: mcp, denied") {
		t.Errorf("the start of the list is gone: %.160q", err.Error())
	}
}
