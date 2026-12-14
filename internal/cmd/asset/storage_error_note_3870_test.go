package asset

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The oversize note stays on its own line after the status line, byte for byte
// (cli#3870: the newline moved out of storageErrorDetail into the caller).
func TestStorageOversizeNoteLayoutIsExact3870(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(strings.Repeat("x", 300<<10)))
	}))
	defer srv.Close()
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	_, err := streamTo(cmd, io.Discard, srv.URL)
	if err == nil {
		t.Fatal("expected an error")
	}
	if want := "download failed: 400 Bad Request\n(response body too large to show)"; err.Error() != want {
		t.Errorf("got %q, want %q", err.Error(), want)
	}
}

func TestWithStorageNote3870(t *testing.T) {
	if got := withStorageNote("m", ""); got != "m" {
		t.Errorf("no note must add nothing, got %q", got)
	}
	if got := withStorageNote("m", "n"); got != "m\nn" {
		t.Errorf("got %q", got)
	}
}

// An unreadable error body gets the same single-newline layout as the oversize
// note (the #3874 note carried its own newline until #3870 moved it out).
func TestStorageUnreadableNoteLayoutIsExact3870(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	_, err := streamTo(cmd, io.Discard, srv.URL)
	if err == nil {
		t.Fatal("expected an error")
	}
	if want := "download failed: 400 Bad Request\n(the error response body could not be read)"; err.Error() != want {
		t.Errorf("got %q, want %q", err.Error(), want)
	}
}
