package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// cli#3988, list half: member list reads memoryMembers, which admits an
// organization OWNER or ADMIN who is not a member (hadron-server#6784), where
// memory(ref:) answers null. It follows hasMore, and falls back to the old read
// only against a server without the field.

// memberPage3988 is one memoryMembers page holding users from..to-1.
func memberPage3988(from, to, total int) string {
	items := []string{}
	for i := from; i < to; i++ {
		items = append(items, fmt.Sprintf(`{"role":"reader","user":{"id":"usr%03d","name":"U%03d","email":null,"handle":null}}`, i, i))
	}
	return fmt.Sprintf(`{"data":{"memoryMembers":{"items":[%s],"total":%d,"hasMore":%t}}}`, strings.Join(items, ","), total, to < total)
}

const oldMemberRead3988 = `{"data":{"memory":{"id":"mem1","members":[{"role":"owner","createdAt":"2026-01-01T00:00:00Z","user":` + memUserJSON + `}]}}}`

const getMemory3988 = `{"data":{"memory":{"id":"mem1","organizationId":"org1","urn":"acme.com::team","name":"Team","class":"group","visibility":"ORGANIZATION","nodeCount":0,"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}}}`

// runMemberList3988 runs `memory member list` against a fake server; answer
// gets the operation and how many times it has now been asked.
func runMemberList3988(t *testing.T, answer func(op string, n int, vars map[string]any) string, args ...string) (map[string]int, string, error) {
	t.Helper()
	calls := map[string]int{}
	var captured map[string]json.RawMessage
	gql, captured := captureGraphQLFunc(t, func(op string) string {
		calls[op]++
		var vars map[string]any
		_ = json.Unmarshal(captured[op], &vars)
		return answer(op, calls[op], vars)
	})
	f, out := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs(append(append([]string{"memory", "member", "list"}, args...), "--server", gql.URL))
	err := root.Execute()
	return calls, out.String(), err
}

// The OWNER case: Query.memory answers null, memoryMembers answers the rows.
func TestMemberListReadsMemoryMembersByURN3988(t *testing.T) {
	calls, out, err := runMemberList3988(t, func(op string, _ int, vars map[string]any) string {
		if op == "GetMemory" || op == "MemoryMembers" {
			return `{"data":{"memory":null}}`
		}
		if vars["ref"] != "hrn:mem:acme.com:team" {
			t.Errorf("the URN should reach the server canonicalized, got %v", vars["ref"])
		}
		return memberPage3988(0, 1, 1)
	}, "acme.com::team", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if calls["GetMemory"] != 0 || calls["MemoryMembers"] != 0 {
		t.Errorf("no read through Query.memory: %v", calls)
	}
	var got []map[string]any
	if e := json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatalf("%v: %q", e, out)
	}
	if len(got) != 1 || got[0]["role"] != "reader" || got[0]["user"].(map[string]any)["id"] != "usr000" {
		t.Errorf("json = %#v", got)
	}
}

func TestMemberListPrintsEveryMemberOnce3988(t *testing.T) {
	const total = 45
	var offsets []float64
	_, out, err := runMemberList3988(t, func(_ string, _ int, vars map[string]any) string {
		off, _ := vars["offset"].(float64)
		offsets = append(offsets, off)
		if vars["limit"] != float64(200) {
			t.Errorf("limit = %v, want the server's largest page", vars["limit"])
		}
		// A server may serve fewer than asked: only hasMore ends the read.
		return memberPage3988(int(off), min(int(off)+20, total), total)
	}, "acme.com::team")
	if err != nil {
		t.Fatal(err)
	}
	for i := range total {
		if n := strings.Count(out, fmt.Sprintf("usr%03d", i)); n != 1 {
			t.Errorf("usr%03d printed %d times", i, n)
		}
	}
	if fmt.Sprint(offsets) != "[0 20 40]" {
		t.Errorf("offsets = %v", offsets)
	}
}

// A list that moved under the read prints nothing rather than a partial list.
func TestMemberListChangedWhilePaging3988(t *testing.T) {
	_, out, err := runMemberList3988(t, func(_ string, n int, _ map[string]any) string {
		if n == 1 {
			return memberPage3988(0, 20, 30)
		}
		return memberPage3988(20, 31, 31)
	}, "acme.com::team")
	if err == nil || !strings.Contains(err.Error(), "changed while paging") {
		t.Errorf("err = %v", err)
	}
	if strings.Contains(out, "usr000") {
		t.Errorf("a partial list was printed: %q", out)
	}
}

func TestMemberListEmpty3988(t *testing.T) {
	_, out, err := runMemberList3988(t, func(string, int, map[string]any) string { return memberPage3988(0, 0, 0) }, "acme.com::team", "--json")
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Errorf("err=%v out=%q", err, out)
	}
}

const noMemoryMembersField3988 = `{"errors":[{"message":"Cannot query field \"memoryMembers\" on type \"Query\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`

func TestMemberListOlderServer3988(t *testing.T) {
	calls, out, err := runMemberList3988(t, func(op string, _ int, vars map[string]any) string {
		switch op {
		case "GetMemory":
			return getMemory3988
		case "MemoryMembers":
			if vars["ref"] != "mem1" {
				t.Errorf("the old read takes the resolved id, got %v", vars["ref"])
			}
			return oldMemberRead3988
		}
		return noMemoryMembersField3988
	}, "acme.com::team")
	if err != nil {
		t.Fatal(err)
	}
	if calls["MemoryMembers"] != 1 || !strings.Contains(out, "usr1") || !strings.Contains(out, "owner") {
		t.Errorf("calls=%v out=%q", calls, out)
	}
}

// On an older server a null memory is still "not found", as before.
func TestMemberListOlderServerUnreadable3988(t *testing.T) {
	_, _, err := runMemberList3988(t, func(op string, _ int, _ map[string]any) string {
		if op == "GetMemory" {
			return `{"data":{"memory":null}}`
		}
		return noMemoryMembersField3988
	}, "acme.com::team")
	if err == nil || exitCodeFor(err) != exitcode.NotFound || strings.Contains(err.Error(), "acme.com") {
		t.Errorf("err = %v", err)
	}
}

// A raw id is read without a lookup, and a null answer on the old read says the
// same as the new path's not-found.
func TestMemberListRawID3988(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	calls, _, err := runMemberList3988(t, func(op string, _ int, vars map[string]any) string {
		if vars["ref"] != id {
			t.Errorf("%s got ref %v", op, vars["ref"])
		}
		if op == "MemoryMembers" {
			return `{"data":{"memory":null}}`
		}
		return noMemoryMembersField3988
	}, id)
	if calls["GetMemory"] != 0 || err == nil || exitCodeFor(err) != exitcode.NotFound || !strings.Contains(err.Error(), "no memory found") {
		t.Errorf("calls=%v err=%v", calls, err)
	}
}

func TestMemberListInvalidRefSendsNothing3988(t *testing.T) {
	calls, _, err := runMemberList3988(t, func(string, int, map[string]any) string { return memberPage3988(0, 0, 0) }, "not a ref")
	if len(calls) != 0 || err == nil || exitCodeFor(err) != exitcode.Usage {
		t.Errorf("calls=%v err=%v", calls, err)
	}
}

func TestMemberListRefusalsDoNotFallBack3988(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"not found":   {`{"errors":[{"message":"memory not found","extensions":{"code":"MEMORY_NOT_FOUND"}}]}`, exitcode.NotFound},
		"forbidden":   {`{"errors":[{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`, exitcode.Forbidden},
		"mixed":       {strings.TrimSuffix(noMemoryMembersField3988, "]}") + `,{"message":"no","extensions":{"code":"FORBIDDEN"}}]}`, 0},
		"page field":  {`{"errors":[{"message":"Cannot query field \"hasMore\" on type \"MemoryMembersPage\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, 0},
		"other field": {`{"errors":[{"message":"Cannot query field \"handle\" on type \"User\".","extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}]}`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			calls, _, err := runMemberList3988(t, func(op string, _ int, _ map[string]any) string {
				if op == "GetMemory" || op == "MemoryMembers" {
					t.Errorf("fell back to %s on %s", op, name)
					return oldMemberRead3988
				}
				return tc.body
			}, "acme.com::team")
			if err == nil || len(calls) != 1 {
				t.Fatalf("err=%v calls=%v", err, calls)
			}
			if tc.want != 0 && exitCodeFor(err) != tc.want {
				t.Errorf("exit = %d, want %d (%v)", exitCodeFor(err), tc.want, err)
			}
			// An unknown memory still names the accepted ref forms.
			if name == "not found" && !strings.Contains(err.Error(), "hrn:mem:<root>:<slug>") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// A refusal from the old read reads as the new path's does, server code kept.
func TestMemberListOldReadRefusal3988(t *testing.T) {
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for name, tc := range map[string]struct {
		code, says string
		want       int
	}{
		"not found": {"MEMORY_NOT_FOUND", "no memory found", exitcode.NotFound},
		"forbidden": {"FORBIDDEN", "no", exitcode.Forbidden},
	} {
		t.Run(name, func(t *testing.T) {
			_, out, err := runMemberList3988(t, func(op string, _ int, _ map[string]any) string {
				if op == "MemoryMembers" {
					return `{"errors":[{"message":"no","extensions":{"code":"` + tc.code + `"}}]}`
				}
				return noMemoryMembersField3988
			}, id, "--json")
			if err == nil || exitCodeFor(err) != tc.want || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err = %v out = %q", err, out)
			}
			if got := serverCode3988(err); got != tc.code {
				t.Errorf("server code = %q, want %q", got, tc.code)
			}
		})
	}
}

// serverCode3988 is the server code --json carries for err.
func serverCode3988(err error) string {
	var c interface{ ServerCode() string }
	if errors.As(err, &c) {
		return c.ServerCode()
	}
	return ""
}
