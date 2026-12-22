package cmd

import (
	"encoding/json"
	"testing"
)

// cli#4311: the CLI reads ama:, hrn: and urn: alike. ama: is the scheme the
// library emits and the one the CLI sends; hrn: and the legacy urn: stay
// accepted on input forever (cor:urn:010). One case per scheme for each kind of
// URN the gate names (node, memory, secret), driven through the commands, so a
// literal scheme check that reads only one spelling fails here and not in front
// of a user.
var urnSchemes4311 = []string{"ama", "hrn", "urn"}

func varsOf4311(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("captured variables are not JSON: %v (%s)", err, raw)
	}
	return v
}

// A node URN in any scheme is accepted by node get and reaches the server as
// typed: the CLI never rewrites a ref the user wrote (the server reads all three
// schemes), it only composes ama: itself.
func TestNodeGetReadsEveryScheme4311(t *testing.T) {
	for _, scheme := range urnSchemes4311 {
		t.Run(scheme, func(t *testing.T) {
			gql, captured := captureGraphQL(t, map[string]string{
				"ResolveUrn": resolveNodeJSON,
				"GetNode":    `{"data":{"node":` + nodeDetailJSON + `}}`,
			})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs([]string{"node", "get", scheme + ":node:acme.com:kb:alpha", "--json", "--server", gql.URL})
			if err := root.Execute(); err != nil {
				t.Fatalf("node get %s: %v", scheme, err)
			}
			if want := scheme + ":node:acme.com:kb:alpha"; varsOf4311(t, captured["ResolveUrn"])["urn"] != want {
				t.Errorf("a %s: node URN was sent as %v, want it verbatim (%s)", scheme, varsOf4311(t, captured["ResolveUrn"])["urn"], want)
			}
		})
	}
}

// The batch path validates a prefixed ref locally and sends it as typed; the
// body (a legacy :: chain included) is never rewritten.
func TestNodeGetBatchReadsEveryScheme4311(t *testing.T) {
	for _, scheme := range urnSchemes4311 {
		t.Run(scheme, func(t *testing.T) {
			gql, captured := captureGraphQL(t, map[string]string{
				"NodeBatch": nodeBatchResult([]string{batchNodeJSON("n1", "alpha"), batchNodeJSON("n2", "beta")}, ""),
			})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs([]string{"node", "get", scheme + ":node:acme.com:kb:alpha", scheme + ":node:acme.com:kb:beta", "--json", "--server", gql.URL})
			if err := root.Execute(); err != nil {
				t.Fatalf("node get (batch) %s: %v", scheme, err)
			}
			refs, _ := varsOf4311(t, captured["NodeBatch"])["refs"].([]any)
			want := []any{scheme + ":node:acme.com:kb:alpha", scheme + ":node:acme.com:kb:beta"}
			if len(refs) != 2 || refs[0] != want[0] || refs[1] != want[1] {
				t.Errorf("%s: node refs sent as %v, want %v", scheme, refs, want)
			}
		})
	}
}

// A memory URN in any scheme, in the flat v2 form and the v1 type word, is
// accepted by memory get and sent as the canonical ama:mem: URN.
func TestMemoryGetReadsEveryScheme4311(t *testing.T) {
	for _, scheme := range urnSchemes4311 {
		for _, typeWord := range []string{"mem", "memory"} {
			ref := scheme + ":" + typeWord + ":acme.com:kb"
			if typeWord == "memory" {
				ref = scheme + ":memory:acme.com::kb"
			}
			t.Run(ref, func(t *testing.T) {
				gql, captured := captureGraphQL(t, map[string]string{
					"GetMemoryDetail": `{"data":{"memory":` + memoryJSON + `}}`,
				})
				f, _ := testFactory(t)
				root := NewRootCmd(f)
				root.SetArgs([]string{"memory", "get", ref, "--server", gql.URL})
				if err := root.Execute(); err != nil {
					t.Fatalf("memory get %s: %v", ref, err)
				}
				if got := varsOf4311(t, captured["GetMemoryDetail"])["ref"]; got != "ama:mem:acme.com:kb" {
					t.Errorf("memory get %s sent %v, want ama:mem:acme.com:kb", ref, got)
				}
			})
		}
	}
}

// A secret URN in any scheme is accepted by secret get. The CLI does not
// interpret a secret ref: it goes to the server as typed, so a scheme the user
// typed is the scheme the server reads. The test records that, so nobody
// mistakes it for a rewrite.
func TestSecretGetReadsEveryScheme4311(t *testing.T) {
	for _, scheme := range urnSchemes4311 {
		t.Run(scheme, func(t *testing.T) {
			ref := scheme + ":secret:alice:github-token"
			_, captured, err := runSecret(t, "", map[string]string{"Secret": `{"data":{"secret":` + appSecretJSON + `}}`}, "get", ref, "--json")
			if err != nil {
				t.Fatalf("secret get %s: %v", ref, err)
			}
			v := varsOf4311(t, captured["Secret"])
			for _, key := range []string{"ref", "id"} {
				if got, ok := v[key]; ok && got != ref {
					t.Errorf("secret get %s sent %s=%v", ref, key, got)
				}
			}
			if len(v) == 0 {
				t.Errorf("secret get %s sent no variables", ref)
			}
		})
	}
}
