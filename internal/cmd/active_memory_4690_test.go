package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// cli#4690, the P3 follow-ups of #4684 (cli#1236): node merge's --into takes the saved memory for a bare
// target whatever the source is; the call sites the table test did not hold are pinned; the merge prompt
// names the memory per side.

const other4690 = "hrn:node:acme.com:other:findings:y"

// mergePrompt4690 runs a merge on a terminal that answers "no" with active saved, and returns the
// confirmation question and everything on stderr.
func mergePrompt4690(t *testing.T, args ...string) (question, stderr string) {
	t.Helper()
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		if op == "ResolveUrn" {
			return resolveNodeJSON
		}
		return `{"errors":[{"message":"stop here"}]}`
	})
	f, out, errOut := testFactoryTTY(t, "n\n")
	cfg := NewRootCmd(f)
	cfg.SetArgs([]string{"config", "set", "memory", active1236})
	if err := cfg.Execute(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"node", "merge"}, args...), "--server", gql.URL))
	_ = root.Execute()
	for _, l := range strings.Split(errOut.String(), "\n") {
		if strings.Contains(l, "About to merge") {
			question = l
		}
	}
	return question, errOut.String()
}

// Item 1: a qualified source with a bare --into used to refuse, because only the source was offered to
// the default. The saved memory now composes with the bare target; a qualified target keeps its own memory.
func TestMergeIntoTakesTheSavedMemoryForABareTargetWhateverTheSource4690(t *testing.T) {
	q, errOut := mergePrompt4690(t, qualified1236, "--into", "findings:z")
	if !strings.Contains(errOut, activeNote1236) {
		t.Errorf("a bare --into must take the saved memory (note on stderr), got %q", errOut)
	}
	want := "About to merge " + qualified1236 + " into findings:z in memory " + active1236
	if !strings.Contains(q, want) {
		t.Errorf("the prompt must name the memory for the target only:\n got %q\nwant it to contain %q", q, want)
	}
}

func TestMergeWithBothSidesQualifiedTakesNoDefault4690(t *testing.T) {
	q, errOut := mergePrompt4690(t, qualified1236, "--into", other4690)
	if q == "" {
		t.Fatalf("the confirmation prompt was never reached, so the checks below would pass for nothing: %q", errOut)
	}
	if strings.Contains(errOut, "using active memory") {
		t.Errorf("two qualified refs name their own memories: no default, no note, got %q", errOut)
	}
	if strings.Contains(q, "in memory") {
		t.Errorf("no side composes with a memory, the prompt must not name one: %q", q)
	}
}

// A missing --into refuses before the saved memory is announced: the note would name a memory the command
// then does not use (BLIND P2 and LOCAL P3 on #4697).
func TestMergeWithoutIntoRefusesWithoutTheDefaultNote4690(t *testing.T) {
	for _, src := range []string{bareLoc1236, qualified1236} {
		errOut, _, err := runAny1236(t, active1236, "node", "merge", src, "--yes")
		if err == nil || exitCodeFor(err) != exitcode.Usage || !strings.Contains(err.Error(), "--into") {
			t.Fatalf("%s: want the --into usage refusal, got %v", src, err)
		}
		if strings.Contains(errOut, "using active memory") {
			t.Errorf("%s: no default note before the refusal, got %q", src, errOut)
		}
	}
}

// A bad --field refuses before the saved memory is announced too (LOCAL P3 on #4697).
func TestMergeWithABadFieldRefusesWithoutTheDefaultNote4690(t *testing.T) {
	errOut, _, err := runAny1236(t, active1236, "node", "merge", bareLoc1236, "--into", "findings:z", "--field", "NOPE", "--yes")
	if err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Fatalf("want the usage refusal for a bad --field, got %v", err)
	}
	if strings.Contains(errOut, "using active memory") {
		t.Errorf("no default note before the refusal, got %q", errOut)
	}
}

// The per-side prompt shipped with #4684; this pins it.
// Item 3: the per-side prompt. Each side names the memory only when it composes with one.
func TestMergePromptNamesTheMemoryPerSide4690(t *testing.T) {
	for _, tc := range []struct{ name, source, into, want string }{
		{"bare source, URN target", bareLoc1236, other4690,
			"About to merge " + bareLoc1236 + " in memory " + active1236 + " into " + other4690 + "."},
		{"URN source, bare target", qualified1236, "findings:z",
			"About to merge " + qualified1236 + " into findings:z in memory " + active1236 + "."},
		{"both bare", bareLoc1236, "findings:z",
			"About to merge " + bareLoc1236 + " in memory " + active1236 + " into findings:z in memory " + active1236 + "."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, _ := mergePrompt4690(t, tc.source, "--into", tc.into)
			if !strings.Contains(q, tc.want) {
				t.Errorf("the question must read\n  %q\ngot\n  %q", tc.want, q)
			}
		})
	}
}

// Item 2: the call sites the 1236 table test did not hold. Each takes the saved memory for a bare ref and
// announces it; given a qualified ref it names its own memory and prints no note. The two recovery
// commands take no ref (-m is their scope), so only the default is pinned for them.
func TestTheRemainingCallSitesTakeTheDefault4690(t *testing.T) {
	cases := []struct {
		name            string
		bare, qualified []string
	}{
		{"node approve", []string{"node", "approve", bareLoc1236}, []string{"node", "approve", qualified1236}},
		{"node verify", []string{"node", "verify", bareLoc1236}, []string{"node", "verify", qualified1236}},
		{"node authoring-check", []string{"node", "authoring-check", bareLoc1236}, []string{"node", "authoring-check", qualified1236}},
		{"node validation record", []string{"node", "validation", "record", bareLoc1236, "--outcome", "PASS"}, []string{"node", "validation", "record", qualified1236, "--outcome", "PASS"}},
		{"node edge-removals", []string{"node", "edge-removals", bareLoc1236}, []string{"node", "edge-removals", qualified1236}},
		{"node recovery list", []string{"node", "recovery", "list"}, nil},
		{"node recovery graph", []string{"node", "recovery", "graph"}, nil},
		{"node recovery get", []string{"node", "recovery", "get", bareLoc1236}, []string{"node", "recovery", "get", qualified1236}},
		{"node sign", []string{"node", "sign", bareLoc1236}, []string{"node", "sign", qualified1236}},
		{"node signatures", []string{"node", "signatures", bareLoc1236}, []string{"node", "signatures", qualified1236}},
		{"node signing-request list", []string{"node", "signing-request", "list", bareLoc1236}, []string{"node", "signing-request", "list", qualified1236}},
		{"node update-batch", []string{"node", "update-batch", bareLoc1236, "--type", "note", "--reason", "r"}, []string{"node", "update-batch", qualified1236, "--type", "note", "--reason", "r"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errOut, _, _ := runAny1236(t, active1236, tc.bare...)
			if strings.Contains(errOut, "unknown command") || strings.Contains(errOut, "accepts") || strings.Contains(errOut, "unknown flag") {
				t.Fatalf("test arguments are wrong for %s: %q", tc.name, errOut)
			}
			if !strings.Contains(errOut, activeNote1236) {
				t.Errorf("a bare loc must take the saved memory (note on stderr), got %q", errOut)
			}
			if tc.qualified == nil {
				return
			}
			errOut, _, _ = runAny1236(t, active1236, tc.qualified...)
			if strings.Contains(errOut, "using active memory") {
				t.Errorf("a qualified ref names its own memory: no default, no note, got %q", errOut)
			}
		})
	}
}

// Item 4 (QA notes on #4684): an asset upload that takes the saved memory and runs to the end through a fake
// storage host, with a file name that is not ASCII. The unit stack has what the live stack lacked (a storage
// host that resolves), so the whole upload is read, not only the memory resolution.
func TestAssetUploadTakesTheSavedMemoryAndANonASCIIName4690(t *testing.T) {
	const saved = "hrn:mem:acme.com:kb" // the v2 form `memory set-active` writes
	fx := newUploadFixture(t, http.StatusOK)
	begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + fx.storeURL +
		`","putHeaders":[{"name":"Content-Type","value":"image/png"}],"storageKey":"k","maxSizeBytes":10485760,` +
		`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
	complete := `{"data":{"completeAssetUpload":{"id":"a1","urn":"hrn:asset:acme.com:kb:assets:a1","filename":"x.png",` +
		`"mimeType":"image/png","sizeBytes":7,"scanStatus":"PENDING","uploadedAt":"2026-08-06T00:00:00Z",` +
		`"memoryId":"mem1","publicUrl":null}}}`
	gql, captured := captureGraphQL(t, map[string]string{
		"GetMemory": assetMemoryResp, "BeginAssetUpload": begin, "CompleteAssetUpload": complete,
	})
	src := writeTempFile(t, "logo-é-日本.png", "PNGDATA")

	f, out := testFactory(t)
	cfg := NewRootCmd(f)
	cfg.SetArgs([]string{"config", "set", "memory", saved})
	if err := cfg.Execute(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "upload", src, "--server", gql.URL, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	// the saved memory is the one the upload was resolved against, and the name reached the begin request intact
	if v := string(captured["GetMemory"]); !strings.Contains(v, "acme.com") || !strings.Contains(v, "kb") {
		t.Errorf("the saved memory must be the one resolved, got GetMemory variables %s", v)
	}
	if v := string(captured["BeginAssetUpload"]); !strings.Contains(v, "logo-é-日本.png") {
		t.Errorf("the non-ASCII file name must reach the begin request, got %s", v)
	}
	if fx.putCalls != 1 || fx.putBody != "PNGDATA" {
		t.Errorf("the file's bytes must reach storage once: calls=%d body=%q", fx.putCalls, fx.putBody)
	}
	var dto struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out.String()), &dto); err != nil {
		t.Fatalf("json: %v\n%s", err, out.String())
	}
	if dto.ID != "a1" {
		t.Errorf("unexpected DTO: %+v", dto)
	}
}
