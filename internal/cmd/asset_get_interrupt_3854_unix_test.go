//go:build !windows

package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// A Ctrl-C mid-transfer must end like any other failed download: no hidden
// .part file, the destination untouched, and the Cancelled exit (cli#3854).
// The test registers its own SIGINT channel so the unfixed binary survives the
// signal and the failure is an assertion, not a killed test process.
func TestAssetGetInterruptLeavesNoPartFile3854(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			assetGetInterrupt3854(t, status)
		})
	}
}

func assetGetInterrupt3854(t *testing.T, status int) {
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT)
	defer signal.Stop(sigs)

	sent := make(chan struct{})
	release := make(chan struct{})
	bytesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(status)
		_, _ = w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		close(sent)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer bytesSrv.Close()
	defer close(release)

	dl := `{"data":{"assetDownloadUrl":{"url":"` + bytesSrv.URL + `","filename":"one.png","mimeType":"image/png","sizeBytes":1000,"expiresAt":"2026-08-06T00:05:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})

	dir := t.TempDir()
	dest := filepath.Join(dir, "out.png")
	if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "get", "a1", "-o", dest, "--force", "--server", gql.URL})
	done := make(chan error, 1)
	go func() { done <- root.Execute() }()

	select {
	case <-sent:
	case <-time.After(10 * time.Second):
		t.Fatal("the transfer never started")
	}
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)

	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("asset get ignored the interrupt")
	}
	if got := exitCodeFor(err); got != exitcode.Cancelled {
		t.Errorf("exit code = %d, want Cancelled (%d); err = %v", got, exitcode.Cancelled, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "out.png" {
		t.Errorf("an interrupted download must leave only the destination; found %v", entries)
	}
	if got, _ := os.ReadFile(dest); string(got) != "original" {
		t.Errorf("the destination must be untouched; got %q", got)
	}
}
