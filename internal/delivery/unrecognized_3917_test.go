package delivery

// cli#3917: a writer killed between the temporary write and the rename leaves
// a file of screen text behind. It is removed, and only by someone who knows
// no writer is using it.

import (
	"os"
	"path/filepath"
	"testing"
)

const leftover3917 = ".unrecognized-123456"

func seed3917(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNextWriteRemovesAnAbandonedTemporary3917(t *testing.T) {
	h := newHarness(t)
	abandoned := filepath.Join(filepath.Dir(rowFile3902(h)), leftover3917)
	seed3917(t, abandoned, "SECRET-ROW from a killed writer")
	h.show3902(odd3902(row3902))
	h.deliver(h.batch())
	rows3902(h)
	if _, err := os.Stat(abandoned); !os.IsNotExist(err) {
		t.Fatalf("the abandoned temporary is still there: %v", err)
	}
}
