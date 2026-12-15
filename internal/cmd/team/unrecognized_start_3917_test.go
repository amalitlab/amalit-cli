package team

// cli#3917: `team host run` removes the temporaries a killed writer of the
// unmatched-row record left behind, when it starts.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/config"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostkey"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

// seedDelivery3917 writes a temporary and three other files into the delivery
// directory under stateDir, and returns the temporary and the others.
func seedDelivery3917(t *testing.T, stateDir string) (string, []string) {
	t.Helper()
	dir := filepath.Join(stateDir, "delivery")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	abandoned := filepath.Join(dir, ".unrecognized-987654")
	others := []string{filepath.Join(dir, "unrecognized.json"), filepath.Join(dir, ".status-1"), filepath.Join(dir, ".record-1")}
	for _, p := range append([]string{abandoned}, others...) {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return abandoned, others
}

func swept3917(t *testing.T, abandoned string, others []string) {
	t.Helper()
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Errorf("the abandoned temporary is still there: %v", err)
	}
	for _, p := range others {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("another file was removed: %v", err)
		}
	}
}

func TestConfigPollerStartRemovesAbandonedTemporaries3917(t *testing.T) {
	dir := t.TempDir()
	abandoned, others := seedDelivery3917(t, dir)
	cfg := &hostpoller.Config{StateFile: filepath.Join(dir, "state.json")}
	newConfigPoller(cfg, &hostServer{}, &hostpoller.State{}, hostkey.Key{Value: "hk_mine"}, func(hostpoller.Event) {})
	swept3917(t, abandoned, others)
}

func TestPlatformHostStartRemovesAbandonedTemporaries3917(t *testing.T) {
	srv, _ := goodServer3237(t, "app-1", "host-1")
	withDeps3237(t, []hostcred.Entry{{Server: srv.URL, AppID: "app-1", HostID: "host-1", Key: key1}})
	if _, _, err := run3237(t, false, "--once"); err != nil {
		t.Fatalf("first run: %v", err)
	}
	dir, err := config.HostStateDir("host-1")
	if err != nil {
		t.Fatal(err)
	}
	abandoned, others := seedDelivery3917(t, dir)
	if _, _, err := run3237(t, false, "--once"); err != nil {
		t.Fatalf("second run: %v", err)
	}
	swept3917(t, abandoned, others)
}

// chmod 0600 sets no owner-only ACL on Windows, so the help does not promise
// owner-only access there.
func TestHostRunHelpQualifiesTheRowFileOnWindows3917(t *testing.T) {
	long := strings.Join(strings.Fields(newCmdTeamHostRun(cmdutil.NewFactory()).Long), " ")
	if !strings.Contains(long, "on Windows") || !strings.Contains(long, "no owner-only access is set") {
		t.Fatalf("the help does not say what Windows gets:\n%s", long)
	}
}
