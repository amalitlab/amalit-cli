package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// truncatedFault3868 promises more bytes than it sends, then drops the
// connection, so the client's body read fails after a complete-looking envelope.
func truncatedFault3868(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := `{"code":"INTERNAL_SERVER_ERROR","requestId":"4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"}`
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// An unreadable error body keeps the caller's own HTTP-status diagnostic and is
// never classified as a fault from the bytes that arrived (cli#3868).
func TestDiscoverUnreadableErrorBodyKeepsStatus3868(t *testing.T) {
	srv := truncatedFault3868(t)
	for name, call := range map[string]func() error{
		"Discover": func() error { _, err := Discover(context.Background(), srv.URL, srv.Client()); return err },
		"ProtectedResource": func() error {
			_, err := DiscoverResource(context.Background(), srv.URL, srv.Client())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := call()
			if err == nil {
				t.Fatal("expected an error")
			}
			if exitcode.FromError(err) != exitcode.Error {
				t.Errorf("want exit code Error, got %d", exitcode.FromError(err))
			}
			msg := err.Error()
			if !strings.Contains(msg, "HTTP 500") || !strings.Contains(msg, "could not be read") {
				t.Errorf("want the status plus the unreadable note, got %q", msg)
			}
			if strings.Contains(msg, "4f0e1c2a") || strings.Contains(msg, "unexpected EOF") {
				t.Errorf("a partial body or the read error text leaked: %q", msg)
			}
		})
	}
}
