package team

// hadron-cli#3781: the health commands on a host file with no key_file keep the stored keys from their children.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostkey"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

func storeKeys3781(t *testing.T, keys ...string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Unlock()
	for i, key := range keys {
		app := strings.Repeat(string(rune('a'+i)), 32)
		if err := s.Put(hostcred.Entry{Server: "https://hadron.example", AppID: app, HostID: "h1", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHealthStatusChildWithAStoredKey3781(t *testing.T) {
	t.Setenv("HADRON_TEST_HEALTH_CHILD", "1")
	t.Setenv("HADRON_TOKEN", "AMBIENT_DECOY")
	t.Setenv("HADRON_HOST_KEY", "")
	t.Setenv("HADRON_LAUNCH_GRANT", "")
	t.Setenv("CONTAINS_KEY", "prefix-SYNTHETIC_ENTRY_KEY_1181-suffix")
	t.Setenv("PATH", "SYNTHETIC_PATH_1181")
	storeKeys3781(t, "SYNTHETIC_OTHER_3781", "SYNTHETIC_ENTRY_KEY_1181")
	raw, code, err := readHealthStatusCommand(context.Background(), filepath.Join(t.TempDir(), "host.yaml"), &hostpoller.Config{})
	if err != nil || code != 0 || string(raw) != health1181Status {
		t.Fatalf("exit %d err %v", code, err)
	}
}

func TestHealthDupesOrcaChildWithAStoredKey3781(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake orca is a shell script")
	}
	storeKeys3781(t, "SYNTHETIC_STORED_3781")
	t.Setenv("CONTAINS_KEY", "prefix-SYNTHETIC_STORED_3781-suffix")
	dir := t.TempDir()
	seen := filepath.Join(dir, "env")
	orca := filepath.Join(dir, "orca")
	if err := os.WriteFile(orca, []byte("#!/bin/sh\n/usr/bin/env > "+seen+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &hostpoller.Config{}
	cfg.Delivery.OrcaBin = orca
	// The sweep's keys, with the store gone unreadable since it resolved them.
	if err := os.Chmod(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hadron", "host-credentials.json"), 0o000); err != nil {
		t.Fatal(err)
	}
	sweepOrcaClient(context.Background(), cfg, []string{"SYNTHETIC_STORED_3781"})
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the fake orca did not run: %v", err)
	}
	if strings.Contains(string(got), "SYNTHETIC_STORED_3781") {
		t.Fatal("a stored key reached the Orca child")
	}
}

// `host run --config` on a stored key scrubs the machine's other hosts' keys too.
func TestConfigPollerScrubsEveryStoredKey3781(t *testing.T) {
	state := hostpoller.EmptyState()
	p := newConfigPoller(&hostpoller.Config{}, &hostServer{}, state, hostkey.Key{Value: "hk_mine", Scrub: []string{"hk_mine", "hk_theirs"}}, func(hostpoller.Event) {})
	if !slices.Contains(p.ScrubKeys(), "hk_theirs") {
		t.Fatal("another host's key is not scrubbed")
	}
}

// The status child resolves its own key, so it is told the server the sweep was given.
func TestHealthStatusChildIsToldTheServer3781(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake child is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "hadron")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for server, want := range map[string]bool{"https://hadron.example": true, "": false} {
		out, _, err := runHealthStatusCommandEnv(withHealthStatusServer(context.Background(), server), bin, "host.yaml", os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(out), "--server "+server); got != want {
			t.Errorf("server %q: child args %q", server, out)
		}
	}
}

// The sweep hands its duplicate phase the keys it resolved: a variable carrying the host key does not reach Orca.
func TestHealthSweepDuplicatePhaseIsGivenTheKeys3781(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake orca is a shell script")
	}
	w := health2027Setup(t)
	t.Setenv("CARRIER_3781", "prefix-SYNTHETIC_HOST_KEY_2027")
	orca := filepath.Join(w.dir, "fake-orca")
	script, err := os.ReadFile(orca)
	if err != nil {
		t.Fatal(err)
	}
	// Only the duplicate phase reads a terminal's screen.
	seen := filepath.Join(w.dir, "read-env")
	logged := strings.Replace(string(script), "#!/bin/sh\n", "#!/bin/sh\nif [ \"$2\" = read ]; then /usr/bin/env > \""+seen+"\"; fi\n", 1)
	if err := os.WriteFile(orca, []byte(logged), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.run(t, false); err != nil {
		t.Fatalf("sweep failed: %v", err)
	}
	env, err := os.ReadFile(seen)
	if err != nil {
		t.Fatalf("the duplicate phase read no terminal: %v", err)
	}
	if strings.Contains(string(env), "SYNTHETIC_HOST_KEY_2027") {
		t.Fatal("the host key reached the duplicate phase's Orca child")
	}
}
