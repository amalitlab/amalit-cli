package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// cli#3823 (SEC F2, Peter's ruling 7698525793): the redactions on the request
// build and on Do in dcr.go and browser.go. A request that cannot be built
// ("%zz") and one that cannot be sent (the transport fails) each quote the URL in
// a *url.Error. The send fails through a RoundTripper with a deterministic
// error, never a real connection (cli#3851).
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("synthetic transport failure")
}

func TestRegisterAndExchangeErrorsPrintNoEndpointSecret3823(t *testing.T) {
	for _, endpoint := range []string{
		"http://u:S3CRET@host.invalid/%zz?k=S3CRET",    // NewRequest fails
		"http://u:S3CRET@host.invalid/reg?k=S3CRET",    // Do fails
		"http://u:S3CRET@host.invalid/reg#frag@S3CRET", // unreadable
	} {
		_, err := registerClient(context.Background(), &http.Client{Transport: failingTransport{}}, endpoint, "http://127.0.0.1:2/cb")
		if err == nil || strings.Contains(err.Error(), "S3CRET") {
			t.Errorf("registerClient(%q): want an error without the secret, got %v", endpoint, err)
		}
		_, err = exchangeCode(context.Background(), &http.Client{Transport: failingTransport{}}, endpoint, "cid", "code", "ver", "http://127.0.0.1:2/cb", "")
		if err == nil || strings.Contains(err.Error(), "S3CRET") {
			t.Errorf("exchangeCode(%q): want an error without the secret, got %v", endpoint, err)
		}
	}
}
