package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

const fault3882 = `{"error":"server_error","request_id":"4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"}`

// endpoint3882 serves status with a body that is truncated (Content-Length
// promises more than is sent), oversized, or whole.
func endpoint3882(t *testing.T, status int, mode string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "truncated":
			w.Header().Set("Content-Length", "5000")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(fault3882))
		case "oversized":
			w.WriteHeader(status)
			_, _ = w.Write([]byte("PARTIAL-" + fault3882 + strings.Repeat("x", 300<<10)))
		case "whole":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(fault3882))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// A token-exchange or registration body that cannot be read whole, or is over
// the cap, is neither classified nor echoed from the bytes that arrived; the
// status stays (cli#3882).
func TestTokenAndRegistrationBodiesAreBounded3882(t *testing.T) {
	type call func(srv *httptest.Server) error
	calls := map[string]call{
		"exchange": func(srv *httptest.Server) error {
			_, err := exchangeCodeWith(context.Background(), srv.Client(), srv.URL, "cid", "code", "ver", "http://127.0.0.1:2/cb", "", true)
			return err
		},
		"register": func(srv *httptest.Server) error {
			_, err := registerClient(context.Background(), srv.Client(), srv.URL, "http://127.0.0.1:2/cb")
			return err
		},
	}
	for name, do := range calls {
		for _, mode := range []string{"truncated", "oversized"} {
			for _, status := range []int{http.StatusInternalServerError, http.StatusBadRequest, http.StatusOK} {
				t.Run(name+"/"+mode+"/"+http.StatusText(status), func(t *testing.T) {
					err := do(endpoint3882(t, status, mode))
					if err == nil {
						t.Fatal("an unreadable or oversized body must fail")
					}
					if _, isFault := api.InternalFaultOf(err); isFault {
						t.Errorf("partial bytes were classified as a fault: %v", err)
					}
					if exitcode.FromError(err) != exitcode.Error {
						t.Errorf("want exit code Error, got %d", exitcode.FromError(err))
					}
					msg := err.Error()
					for _, leak := range []string{"4f0e1c2a", "PARTIAL", "server_error", "unexpected EOF"} {
						if strings.Contains(msg, leak) {
							t.Errorf("%q leaked: %q", leak, msg)
						}
					}
					want := "response body could not be read"
					if mode == "oversized" {
						want = api.OversizedBodyNote
					}
					if !strings.Contains(msg, want) {
						t.Errorf("want %q in %q", want, msg)
					}
					if status != http.StatusOK && !strings.Contains(msg, "HTTP "+strconv.Itoa(status)) {
						t.Errorf("the status must stay: %q", msg)
					}
				})
			}
		}
	}
}

// Control: the same fault body, read whole, is classified, so the absence of a
// fault above comes from the bounded read and not from the fixture (cli#3896).
func TestWholeFaultBodyIsClassified3896(t *testing.T) {
	srv := endpoint3882(t, http.StatusInternalServerError, "whole")
	for name, do := range map[string]func(*httptest.Server) error{"exchange": exchange3896, "register": register3896} {
		if _, isFault := api.InternalFaultOf(do(srv)); !isFault {
			t.Errorf("%s: a whole fault body must be classified", name)
		}
	}
}
