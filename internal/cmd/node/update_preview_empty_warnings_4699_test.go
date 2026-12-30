package node

import (
	"encoding/json"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4699: a dry run's --json `warnings` is always a list. writeUpdatePreview turns a nil slice into [] itself, so a
// caller that hands it nil (none does today: the command starts from an empty slice) still prints [] and never null.
// Read from the decoded JSON, not from the writer's spacing.
func TestUpdatePreviewNilWarningsPrintAnEmptyList4699(t *testing.T) {
	streams, out, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: streams, JSON: true}
	stored := &gen.GetNodeNode{Id: "n1", Urn: "hrn:node:acme.com:kb:a", Loc: "a"}
	changed := func(fl string) bool { return fl == "name" }
	if err := writeUpdatePreview(f, stored, changed, "", false, nil, nil); err != nil {
		t.Fatal(err)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if got := string(d["warnings"]); got != "[]" {
		t.Fatalf("warnings = %s, want []", got)
	}
}
