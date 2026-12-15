package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func exchange3896(srv *httptest.Server) error {
	_, err := exchangeCodeWith(context.Background(), srv.Client(), srv.URL, "cid", "code", "ver", "http://127.0.0.1:2/cb", "", true)
	return err
}

func register3896(srv *httptest.Server) error {
	_, err := registerClient(context.Background(), srv.Client(), srv.URL, "http://127.0.0.1:2/cb")
	return err
}

// The whole message for a body that cannot be read whole: one pair of
// parentheses, the status on both branches, "error response" only for an error
// status, and the revoke hint only where a key may have been issued (cli#3896).
func TestBodyFailureWording3896(t *testing.T) {
	const (
		big    = "(response body too large to show)"
		cut    = "(the response body could not be read)"
		errCut = "(the error response body could not be read)"
		revoke = "; a key may have been issued and was not stored: if so, revoke it on the portal's API keys page"
	)
	for _, tc := range []struct {
		name   string
		do     func(*httptest.Server) error
		status int
		mode   string
		want   string
	}{
		{"exchange 200 oversized", exchange3896, 200, "oversized", "token response could not be used: HTTP 200 " + big + revoke},
		{"exchange 200 truncated", exchange3896, 200, "truncated", "token response could not be used: HTTP 200 " + cut + revoke},
		{"exchange 500 oversized", exchange3896, 500, "oversized", "token exchange returned HTTP 500 " + big},
		{"exchange 500 truncated", exchange3896, 500, "truncated", "token exchange returned HTTP 500 " + errCut},
		{"register 201 oversized", register3896, 201, "oversized", "client registration response could not be used: HTTP 201 " + big},
		{"register 201 truncated", register3896, 201, "truncated", "client registration response could not be used: HTTP 201 " + cut},
		{"register 200 truncated", register3896, 200, "truncated", "client registration response could not be used: HTTP 200 " + cut},
		{"register 500 oversized", register3896, 500, "oversized", "client registration returned HTTP 500 " + big},
		{"register 500 truncated", register3896, 500, "truncated", "client registration returned HTTP 500 " + errCut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.do(endpoint3882(t, tc.status, tc.mode))
			if err == nil || err.Error() != tc.want {
				t.Errorf("got  %v\nwant %s", err, tc.want)
			}
		})
	}
}

// A whole non-2xx body is echoed as one bounded line: a misbehaving server can
// neither act on the terminal, start a line of its own, nor flood it (cli#3896).
func TestEchoedErrorBodyIsOneShortLine3896(t *testing.T) {
	body := "  denied\x1b[31m\r\nhadron: signed in\u202e\u009b " + strings.Repeat("é", 4000) + "TAIL"
	for name, tc := range map[string]struct {
		do     func(*httptest.Server) error
		prefix string
	}{
		"exchange": {exchange3896, "token exchange returned HTTP 400: "},
		"register": {register3896, "client registration returned HTTP 400: "},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)
			err := tc.do(srv)
			if err == nil {
				t.Fatal("a 400 must fail")
			}
			echo, ok := strings.CutPrefix(err.Error(), tc.prefix)
			if !ok || !strings.HasPrefix(echo, "denied") {
				t.Fatalf("want %q then the body's start, got %.120q", tc.prefix, err.Error())
			}
			if i := strings.IndexFunc(echo, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }); i >= 0 {
				t.Errorf("a control or format character survived at %d: %.60q", i, echo)
			}
			if n := utf8.RuneCountInString(echo); n != 256 || !strings.HasSuffix(echo, "…") {
				t.Errorf("echo is %d runes, want 256 ending in an ellipsis", n)
			}
		})
	}
}
