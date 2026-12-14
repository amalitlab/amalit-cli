package urlsec

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Go's dial, response-header and Client.Timeout errors all match
// context.DeadlineExceeded; each keeps its own safe text (cli#3883). The errors
// come from net/http itself, so a changed Go text shows up here.
func TestRedactErrEachTimeoutKeepsItsOwnText(t *testing.T) {
	stall := func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	h1 := httptest.NewServer(http.HandlerFunc(stall))
	defer h1.Close()
	h2 := httptest.NewUnstartedServer(http.HandlerFunc(stall))
	h2.EnableHTTP2 = true
	h2.StartTLS()
	defer h2.Close()
	h2Transport := h2.Client().Transport.(*http.Transport).Clone()
	h2Transport.ResponseHeaderTimeout = 50 * time.Millisecond

	for name, tc := range map[string]struct {
		client *http.Client
		url    string
		want   string
	}{
		"dial": {
			&http.Client{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Nanosecond}).DialContext}},
			h1.URL, "dial tcp: i/o timeout",
		},
		"response header": {
			&http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 50 * time.Millisecond}},
			h1.URL, "net/http: timeout awaiting response headers",
		},
		"response header, HTTP/2": {
			&http.Client{Transport: h2Transport},
			h2.URL, "http2: timeout awaiting response headers",
		},
		"Client.Timeout": {
			&http.Client{Timeout: 50 * time.Millisecond},
			h1.URL, "request timed out (Client.Timeout exceeded while awaiting headers)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			raw := tc.url + "/p?k=S3CRET"
			resp, err := tc.client.Get(raw)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request unexpectedly succeeded")
			}
			red := RedactErr(err, raw)
			if got, want := red.Error(), Redact(raw)+": "+tc.want; got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
			// Go's HTTP/2 header timeout does not match DeadlineExceeded, so
			// the check is the one every case supports.
			var ue *url.Error
			if !errors.As(red, &ue) || !ue.Timeout() {
				t.Error("classification lost")
			}
		})
	}
}

// The timeout branches print fixed text and OpError parts only: whatever a
// wrapper or a decorated message says around them stays out.
func TestRedactErrTimeoutTextPrintsNothingFromTheCause(t *testing.T) {
	const raw = "http://h.example/p"
	for name, cause := range map[string]error{
		"a wrapped dial timeout": fmt.Errorf("via http://u:S3CRET@h/: %w",
			&net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}),
		"a decorated Client.Timeout":  decoratedTimeout(`Get "http://u:S3CRET@h/" (Client.Timeout exceeded while awaiting headers)`),
		"a look-alike header timeout": decoratedTimeout("S3CRET net/http: timeout awaiting response headers"),
	} {
		got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: cause}, raw).Error()
		if strings.Contains(got, "S3CRET") {
			t.Errorf("%s: leaks: %q", name, got)
		}
	}
}

type decoratedTimeout string

func (e decoratedTimeout) Error() string        { return string(e) }
func (e decoratedTimeout) Timeout() bool        { return true }
func (e decoratedTimeout) Temporary() bool      { return true }
func (e decoratedTimeout) Is(target error) bool { return target == context.DeadlineExceeded }

// OpError.Op and .Net are strings the error supplies: only the labels Go itself
// sets are printed, on the timeout and the non-timeout branch (cli#3887 F1).
func TestRedactErrOpErrorPrintsOnlyKnownLabels(t *testing.T) {
	const raw = "http://h.example/p"
	for name, tc := range map[string]struct {
		op   *net.OpError
		want string
	}{
		"marked op, timeout":   {&net.OpError{Op: "S3CRETop", Net: "tcp", Err: context.DeadlineExceeded}, "network tcp: i/o timeout"},
		"marked net, timeout":  {&net.OpError{Op: "dial", Net: "S3CRETnet", Err: context.DeadlineExceeded}, "dial: i/o timeout"},
		"marked op and net":    {&net.OpError{Op: "S3CRETop", Net: "S3CRETnet", Err: errors.New("x")}, "network: network error"},
		"marked with an errno": {&net.OpError{Op: "S3CRETop", Net: "S3CRETnet", Err: syscall.ECONNREFUSED}, "network: connection refused"},
		"known, proxy":         {&net.OpError{Op: "proxyconnect", Net: "tcp", Err: syscall.ECONNREFUSED}, "proxyconnect tcp: connection refused"},
		"known, no network":    {&net.OpError{Op: "remote error", Err: errors.New("x")}, "remote error: network error"},
	} {
		got := RedactErr(&url.Error{Op: "Get", URL: raw, Err: tc.op}, raw).Error()
		if want := raw + ": " + tc.want; got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
