package team

import (
	"strings"
	"testing"
)

// cli#3823 (LOCAL F4): the import warnings named both servers whole.
func TestImportServerWarning3823DropsSecrets(t *testing.T) {
	const secret = "S3CRET3823"
	for _, tc := range []struct{ file, active string }{
		{"https://" + secret + "@file.example/?k=" + secret, "https://active.example/#" + secret},
		{"https://" + secret + "@file.example", "not a url " + secret},
	} {
		got := importServerWarning(tc.file, tc.active)
		if got == "" {
			t.Fatalf("no warning for %q vs %q", tc.file, tc.active)
		}
		if strings.Contains(got, secret) {
			t.Errorf("warning carries the secret: %s", got)
		}
	}
}

func TestRedactIfSet3823(t *testing.T) {
	if got := redactIfSet3823("  "); got != "  " {
		t.Errorf("an empty file server must stay as is, got %q", got)
	}
	if got := redactIfSet3823("https://u:p@h.example/?k=1"); strings.ContainsAny(got, "@?") && !strings.Contains(got, "query or fragment") {
		t.Errorf("not redacted: %q", got)
	}
	if got := redactIfSet3823("https://u:p@h.example/?k=1"); strings.Contains(got, "u:p") || strings.Contains(got, "k=1") {
		t.Errorf("not redacted: %q", got)
	}
}
