package hostkey

// hadron-cli#3781: what a --config command scrubs from a child's environment. The choice of key is pinned
// through the commands (internal/cmd/team_host_config_store_3781_test.go).

import (
	"context"
	"slices"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/cmdutil"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/hostcred"
	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

func seed(t *testing.T, entries ...hostcred.Entry) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, err := hostcred.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Unlock()
	for _, e := range entries {
		if err := s.Put(e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEveryStoredKeyIsScrubbed(t *testing.T) {
	const app = "0123456789abcdef0123456789abcdef"
	seed(t,
		hostcred.Entry{Server: "https://a.example", AppID: app, HostID: "h1", Key: "hk_mine"},
		hostcred.Entry{Server: "https://b.example", AppID: app, HostID: "h2", Key: "hk_theirs"})
	cfg := &hostpoller.Config{Server: "https://a.example", App: app, StateFile: t.TempDir() + "/state.json"}
	k, err := Resolve(context.Background(), &cmdutil.Factory{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	child, err := ScrubKeys(cfg)
	if err != nil {
		t.Fatal(err)
	}
	environ := []string{"KEEP=1", "A=x-hk_mine", "B=hk_theirs", "HADRON_TOKEN=person"}
	for name, keys := range map[string][]string{"resolved": k.Scrub, "child": child} {
		if got := Scrubbed(environ, keys); !slices.Equal(got, []string{"KEEP=1"}) {
			t.Errorf("%s: the child keeps %v", name, got)
		}
	}
}

func TestScrubKeysWithNoKeyAtAll(t *testing.T) {
	seed(t)
	_, err := ScrubKeys(&hostpoller.Config{})
	if exitcode.FromError(err) != exitcode.AuthRequired {
		t.Fatalf("want exit 3, got %v", err)
	}
}
