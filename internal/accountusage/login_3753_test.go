package accountusage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const loginFixture3753 = `{"claudeAiOauth":{"accessToken":"SENTINEL","expiresAt":1793480000000,"refreshTokenExpiresAt":1798761600123}}`

func writeLogin3753(t *testing.T, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "acct")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, LoginRel), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The operator's config dir may be a link; the login inside it is still read.
func TestReadLoginExpiryThroughALinkedConfigDir3753(t *testing.T) {
	dir := writeLogin3753(t, loginFixture3753)
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symlinks")
	}
	at, ok, err := ReadLoginExpiry(Account{Family: "claude", ConfigDir: link})
	if err != nil || !ok || !at.Equal(time.UnixMilli(1798761600123)) {
		t.Errorf("got %v %v %v", at, ok, err)
	}
}

// Only a claude account's login is ever opened.
func TestReadLoginExpiryReadsOnlyClaude3753(t *testing.T) {
	dir := writeLogin3753(t, loginFixture3753)
	for _, fam := range []string{"codex", "glm", "other"} {
		if at, ok, err := ReadLoginExpiry(Account{Family: fam, ConfigDir: dir}); ok || err != nil || !at.IsZero() {
			t.Errorf("%s: got %v %v %v", fam, at, ok, err)
		}
	}
}

// Every failure is the one fixed error: no path, no OS or decoder words.
func TestReadLoginExpiryFailuresCarryNoDetail3753(t *testing.T) {
	big := writeLogin3753(t, loginFixture3753)
	if err := os.Truncate(filepath.Join(big, LoginRel), maxLoginBytes+1); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"malformed": writeLogin3753(t, `{"claudeAiOauth":SENTINEL`),
		"fraction":  writeLogin3753(t, `{"claudeAiOauth":{"refreshTokenExpiresAt":1798761600123.5}}`),
		"oversized": big,
	} {
		if _, ok, err := ReadLoginExpiry(Account{Family: "claude", ConfigDir: dir}); ok || !errors.Is(err, ErrLoginUnreadable) || err.Error() != ErrLoginUnreadable.Error() {
			t.Errorf("%s: got %v %v", name, ok, err)
		}
	}
}
