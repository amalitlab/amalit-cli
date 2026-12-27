package cmd

import (
	"strings"
	"testing"
)

const appNodesEmptyPage4470 = `{"data":{"appNodesPage":{"items":[],"total":0,"hasMore":false}}}`

func appNodesFilter4470(t *testing.T, flags ...string) (map[string]any, bool) {
	t.Helper()
	gql, captured := captureGraphQL(t, map[string]string{"AppNodesPage": appNodesEmptyPage4470})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append([]string{"app", "nodes", appNodesRef1626, "--json", "--server", gql.URL}, flags...))
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	vars, present := varsOf(t, captured, "AppNodesPage")
	if !present {
		t.Fatal("no page read")
	}
	filter, has := vars["filter"].(map[string]any)
	return filter, has
}

// cli#4470: --exclude-channel-roots sends NodeFilter.excludeChannelRoots: true, and nothing else changes with it.
func TestAppNodesExcludeChannelRootsSendsTrue4470(t *testing.T) {
	filter, has := appNodesFilter4470(t, "--exclude-channel-roots")
	if !has || len(filter) != 1 || filter["excludeChannelRoots"] != true {
		t.Fatalf("filter=%v, want only excludeChannelRoots:true", filter)
	}
}

// Without the flag the request is the one it was: no filter at all, and no excludeChannelRoots key beside other filters.
func TestAppNodesWithoutTheFlagLeavesTheRequestUnchanged4470(t *testing.T) {
	if filter, has := appNodesFilter4470(t); has {
		t.Fatalf("unset filter must be omitted: %v", filter)
	}
	filter, _ := appNodesFilter4470(t, "--prefix", "tasks:")
	if _, has := filter["excludeChannelRoots"]; has || filter["locPrefix"] != "tasks:" {
		t.Fatalf("filter=%v, want only locPrefix", filter)
	}
}

// It combines with the other filters, and an explicit =false is forwarded as the neighbouring boolean flags are.
func TestAppNodesExcludeChannelRootsCombinesAndFalseIsForwarded4470(t *testing.T) {
	filter, _ := appNodesFilter4470(t, "--exclude-channel-roots", "--runnable", "--prefix", "chat:")
	if filter["excludeChannelRoots"] != true || filter["isRunnable"] != true || filter["locPrefix"] != "chat:" {
		t.Fatalf("filter=%v", filter)
	}
	filter, _ = appNodesFilter4470(t, "--exclude-channel-roots=false")
	if v, has := filter["excludeChannelRoots"]; !has || v != false {
		t.Fatalf("filter=%v, want excludeChannelRoots:false", filter)
	}
}

// Against a server that does not know the field the flag fails with the server's own refusal, after ONE request, and
// nothing else is read or changed (no retry without the flag). Requests are counted per call: the captured map is keyed by
// operation name, so its length would not see a second AppNodesPage.
func TestAppNodesExcludeChannelRootsAgainstAServerWithoutTheField4470(t *testing.T) {
	var ops []string
	gql, _ := captureGraphQLFunc(t, func(op string) string {
		ops = append(ops, op)
		return `{"errors":[{"message":"Field \"excludeChannelRoots\" is not defined by type \"NodeFilter\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"app", "nodes", appNodesRef1626, "--exclude-channel-roots", "--json", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatalf("a server without the field must refuse: %s", out.String())
	}
	if !strings.Contains(err.Error(), "excludeChannelRoots") {
		t.Errorf("the refusal must carry the server's own words: %v", err)
	}
	if len(ops) != 1 || ops[0] != "AppNodesPage" {
		t.Errorf("one AppNodesPage request, no retry without the flag, nothing else: %v", ops)
	}
	if strings.Contains(out.String(), "items") {
		t.Errorf("nothing is printed on a refusal: %s", out.String())
	}
}
