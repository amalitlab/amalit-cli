package auth

import (
	"strings"
	"testing"
)

func TestLoginInstallCommandNeverRepeatsASecretURL3823(t *testing.T) {
	if got := loginInstallCommand("https://hadron.example"); !strings.Contains(got, "--server https://hadron.example") {
		t.Errorf("a plain URL must be repeated: %s", got)
	}
	for _, raw := range []string{"https://u:S3CRET@h.example", "https://h.example/?k=S3CRET", "https://h.example/#S3CRET", "https://user:123/S3CRET@h.example", "https://user:123/S3CRET?tail@h.example", "https://user:123/S3CRET#tail@h.example"} {
		if got := loginInstallCommand(raw); strings.Contains(got, "S3CRET") {
			t.Errorf("loginInstallCommand(%q) leaks: %s", raw, got)
		}
	}
}
