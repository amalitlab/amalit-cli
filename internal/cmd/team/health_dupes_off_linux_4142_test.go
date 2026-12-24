//go:build !windows

package team

import (
	"strings"
	"testing"
)

// hadron-cli#4142: the duplicate sweep reads /proc, which only Linux has. Off Linux it used to find no agents,
// say nothing, and still close bare-shell tabs. It now reports one skip and touches nothing.
func TestHealthDupesSkipsOffLinuxAndClosesNoTab4142(t *testing.T) {
	w := health2027Setup(t) // poses as Linux; this test then poses as macOS (its cleanup restores the real OS)
	dupesGOOS = "darwin"
	w.setTerminals(t, []health2027Term{
		{Handle: "term_agent", Tab: "tab-agent", Screen: []string{"✻ Compiling…", "  go build ./..."}},
		{Handle: "term_bare", Tab: "tab-bare", Screen: []string{"orca@orca1:~$"}},
	})
	dto, _, err := w.run(t, false, "--dry-run=false")
	if err != nil {
		t.Fatalf("sweep failed: %v", err)
	}
	if len(dto.Fixes) != 0 {
		t.Errorf("off Linux the sweep fixes nothing: %+v", dto.Fixes)
	}
	var skip *health2027Skip
	for i := range dto.Skips {
		if dto.Skips[i].Code == "needs-linux" {
			skip = &dto.Skips[i]
		}
	}
	if skip == nil {
		t.Fatalf("one skip row with the code needs-linux; got %+v", dto.Skips)
	}
	if closes := w.closes(); strings.TrimSpace(closes) != "" {
		t.Errorf("no tab is closed off Linux: %q", closes)
	}
}
