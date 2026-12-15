package team

import (
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/hostpoller"
)

// cli#3902: the poller keeps the unmatched row. The one-shot delivery of
// `team chat post --push` does not: each post would start a new episode and
// replace the poller's entry.
func TestPostPushDelivererKeepsNoUnrecognizedRow3902(t *testing.T) {
	cfg := &hostpoller.Config{StateFile: t.TempDir() + "/state.json"}
	if d := newPostHostDeliverer(nil, cfg, &hostpoller.State{}); d.Unrecognized != nil {
		t.Fatalf("the push path records to %s", d.Unrecognized.Path)
	}
}
