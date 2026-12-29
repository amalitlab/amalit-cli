package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4620: three server behaviours the CLI must say. Quoted sources: schema/schema.graphql publishAgentImport
// (amalit-server#9156, version note 9169.md), transferMemoryOwnership (#9197, cor:dmo:060:01), Memory.canDelete (#8892).

func TestAgentImportPublishAlreadyExists4620(t *testing.T) {
	refusal := `{"errors":[{"message":"Import already exists at another position","extensions":{"code":"AGENT_IMPORT_ALREADY_EXISTS"}}]}`
	gql, _ := captureGraphQL(t, map[string]string{"PublishAgentImportWithGrantReport": refusal})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"agent", "import", "publish", "par1", "imp1", "--position", "4", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a different position must be refused")
	}
	if got := exitCodeFor(err); got != exitcode.Conflict {
		t.Errorf("exit code = %d, want %d (Conflict): %v", got, exitcode.Conflict, err)
	}
	if !strings.Contains(err.Error(), "nothing was written") || !strings.Contains(err.Error(), "same position") {
		t.Errorf("message must say a different position is refused and the same one is a no-op: %q", err.Error())
	}
}

func TestAgentImportPublishIdenticalIsNoOp4620(t *testing.T) {
	ok := `{"data":{"publishAgentImportWithGrantReport":{"agentImport":` + importJSON58 + `,"grantRequests":null}}}`
	gql, _ := captureGraphQL(t, map[string]string{"PublishAgentImportWithGrantReport": ok})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"agent", "import", "publish", "par1", "imp1", "--position", "3", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("an identical publish answers the existing import: %v", err)
	}
	if !strings.Contains(out.String(), "imported imp1 into par1") {
		t.Errorf("output = %q", out.String())
	}
}

func TestHelpSaysServerBehaviours4620(t *testing.T) {
	cases := []struct {
		args []string
		want []string
		not  []string
	}{
		{[]string{"agent", "import", "publish", "--help"}, []string{"AGENT_IMPORT_ALREADY_EXISTS", "same position"}, nil},
		{[]string{"memory", "transfer", "--help"}, []string{"turns the memory's authored remote images off", "cor:dmo:060:01"}, nil},
		{[]string{"memory", "rm", "--help"}, []string{"Channels are deleted"}, []string{"refused until the Channel"}},
	}
	for _, c := range cases {
		f, out := testFactory(t)
		root := NewRootCmd(f)
		root.SetOut(out)
		root.SetArgs(c.args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		help := strings.Join(strings.Fields(out.String()), " ")
		for _, w := range c.want {
			if !strings.Contains(help, w) {
				t.Errorf("%v help lacks %q", c.args, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(help, w) {
				t.Errorf("%v help still says %q", c.args, w)
			}
		}
	}
}

func TestMemoryTransferPreviewSaysRemoteImagesOff4620(t *testing.T) {
	preview := strings.Replace(transferPreview, `"dependents":[{"kind":"nodes","count":3,"handling":"CARRY"}]`,
		`"dependents":[{"kind":"Remote images","count":1,"handling":"REMOVE"}]`, 1)
	server, _ := transferServer(t, preview)
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"memory", "transfer", "alice:notes", "--org", "acme.com", "--class", "knowledge", "--server", server.URL})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "authored remote images in this memory will be turned off") &&
		!strings.Contains(out.String(), "Authored remote images in this memory will be turned off") {
		t.Errorf("preview must say remote images go off: %q", out.String())
	}
	// Count 0 (already off): no claim of a change.
	off := strings.Replace(preview, `"count":1`, `"count":0`, 1)
	server2, _ := transferServer(t, off)
	f2, out2 := testFactory(t)
	root2 := NewRootCmd(f2)
	root2.SetArgs([]string{"memory", "transfer", "alice:notes", "--org", "acme.com", "--class", "knowledge", "--server", server2.URL})
	if err := root2.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out2.String(), "turned off") {
		t.Errorf("count 0 must not claim a change: %q", out2.String())
	}
}
