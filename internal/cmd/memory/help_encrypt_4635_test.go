package memory

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
)

// cli#4635 (hadron-server#6909, amalit-server#9257): a personal memory can be encrypted too, by its owner signed in as
// themselves, never an App key; an encrypted memory is not shared; and the refusals carry codes. The help of the
// commands that meet those rules says so, and no page still says only a private memory can be encrypted.
func helpOf4635(t *testing.T, path string) *cobra.Command {
	t.Helper()
	var found *cobra.Command
	walk(NewCmdMemory(cmdutil.NewFactory()), func(c *cobra.Command) {
		if strings.HasSuffix(c.CommandPath(), path) {
			found = c
		}
	})
	if found == nil {
		t.Fatalf("%q not found", path)
	}
	return found
}

func mustSay4635(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	flat := strings.Join(strings.Fields(text), " ")
	for _, want := range wants {
		if !strings.Contains(flat, want) {
			t.Errorf("%s does not say %q:\n%s", what, want, text)
		}
	}
}

func TestEncryptHelpNamesPersonalOwnerAndRefusals4635(t *testing.T) {
	c := helpOf4635(t, "memory encrypt")
	mustSay4635(t, "encrypt Short", c.Short, "personal or private")
	mustSay4635(t, "encrypt Long", c.Long,
		"personal or private",
		"signed in as themselves",
		"never an App key, a run, a worker or a bound session",
		"MEMORY_HAS_SHARES",
		"MEMORY_HAS_GIT_MIRROR",
	)
	if strings.Contains(c.Short, "a private memory") || strings.Contains(c.Long, "Only a memory of class private") {
		t.Errorf("encrypt still says only a private memory can be encrypted:\n%s\n%s", c.Short, c.Long)
	}
}

func TestSetAndGroupHelpSayPersonalCanBeEncrypted4635(t *testing.T) {
	set := helpOf4635(t, "memory set")
	mustSay4635(t, "set Long", set.Long, "personal your own notes", "private only you, ever", "Both can be encrypted", "MEMORY_ENCRYPTED")
	if strings.Contains(set.Long, "The only class that can be encrypted") {
		t.Errorf("set still says private is the only class that can be encrypted:\n%s", set.Long)
	}
	group := helpOf4635(t, "memory")
	mustSay4635(t, "memory group", group.Long, "encrypt a personal or private memory")
	if strings.Contains(group.Long, "encrypt a private memory") {
		t.Errorf("the memory group page still says a private memory:\n%s", group.Long)
	}
}

func TestShareHelpSaysAnEncryptedMemoryIsNotShared4635(t *testing.T) {
	share := helpOf4635(t, "memory share")
	mustSay4635(t, "share Long", share.Long, "An encrypted memory is not shared", "EncryptedMemoryNotShareableError", "MEMORY_HAS_SHARES")
}

func TestSyncSetTokenHelpNamesTheEncryptedPersonalRefusal4635(t *testing.T) {
	c := helpOf4635(t, "memory sync set-token")
	mustSay4635(t, "set-token Long", c.Long, "encrypted personal memory", "MEMORY_ENCRYPTED")
}
