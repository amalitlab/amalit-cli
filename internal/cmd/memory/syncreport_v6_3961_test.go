package memory

import (
	"strconv"
	"testing"
)

// hadron-cli#3961: Git-sync report versions 5 and 6 (cor:int:010:01; produced by
// hadron-server#6153 and #6638). Version 5 adds the `instruction_placement` kind
// (INSTRUCTION_ROLE_INVALID, INSTRUCTION_NOT_IN_SYSTEM_MEMORY); version 6 adds
// `spec_placement` (SPEC_NOT_ALLOWED_IN_AGENT_MEMORY). Each version is the previous
// one plus its additions. Helpers are those of syncreport_v3_3506_test.go.

const (
	v5RoleEntry   = `{"kind":"instruction_placement","loc":"inst:a","code":"INSTRUCTION_ROLE_INVALID"}`
	v5PlaceEntry  = `{"kind":"instruction_placement","loc":"inst:b","code":"INSTRUCTION_NOT_IN_SYSTEM_MEMORY"}`
	v6SpecEntry   = `{"kind":"spec_placement","loc":"spec:c","code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}`
	v6SpecBadCode = `{"kind":"spec_placement","loc":"DO_NOT_PRINT","code":"INSTRUCTION_ROLE_INVALID"}`
)

// A committed version 5 report renders its instruction_placement entries (both codes).
func TestSyncReportV5RendersInstructionPlacement3961(t *testing.T) {
	text, dto := renderSyncReport(t, v3Report(5, "partial", v5RoleEntry+","+v5PlaceEntry, ""))
	wantContains(t, text,
		"sync: last sync committed with 2 file(s) skipped or held",
		`- instruction placement: "inst:a" (INSTRUCTION_ROLE_INVALID)`,
		`- instruction placement: "inst:b" (INSTRUCTION_NOT_IN_SYSTEM_MEMORY)`)
	rep, _ := dto["syncReport"].(map[string]any)
	if dto["syncReportStatus"] != "recorded" || rep == nil || rep["version"] != float64(5) {
		t.Fatalf("json = %v", dto)
	}
	entries, _ := rep["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("--json entries = %v, want 2", entries)
	}
	e, _ := entries[0].(map[string]any)
	if e["kind"] != "instruction_placement" || e["loc"] != "inst:a" || e["code"] != "INSTRUCTION_ROLE_INVALID" {
		t.Errorf("--json entry = %v", e)
	}
}

// A committed version 6 report renders its spec_placement entry, text and --json.
func TestSyncReportV6RendersSpecPlacement3961(t *testing.T) {
	text, dto := renderSyncReport(t, v3Report(6, "partial", v6SpecEntry, ""))
	wantContains(t, text, `- spec placement: "spec:c" (SPEC_NOT_ALLOWED_IN_AGENT_MEMORY)`)
	rep, _ := dto["syncReport"].(map[string]any)
	if dto["syncReportStatus"] != "recorded" || rep == nil || rep["version"] != float64(6) {
		t.Fatalf("json = %v", dto)
	}
	entries, _ := rep["entries"].([]any)
	e, _ := entries[0].(map[string]any)
	if len(entries) != 1 || e["kind"] != "spec_placement" || e["loc"] != "spec:c" || e["code"] != "SPEC_NOT_ALLOWED_IN_AGENT_MEMORY" {
		t.Errorf("--json entries = %v", entries)
	}
}

// Version 6 is version 5 plus its addition: one sync can carry both kinds, and
// every older kind still reads in it.
func TestSyncReportV6CarriesBothNewKindsAndOlderOnes3961(t *testing.T) {
	text, dto := renderSyncReport(t, v3Report(6, "partial",
		`{"kind":"protected","loc":"a:b","code":"PROTECTED_LOC"},`+v5RoleEntry+","+v6SpecEntry+`,`+
			`{"kind":"reserved_key","loc":"cfg:s","code":"JSON_KEY_RESERVED"}`, ""))
	wantContains(t, text,
		"4 file(s) skipped or held",
		`- protected: "a:b" (PROTECTED_LOC)`,
		`- instruction placement: "inst:a" (INSTRUCTION_ROLE_INVALID)`,
		`- spec placement: "spec:c" (SPEC_NOT_ALLOWED_IN_AGENT_MEMORY)`,
		`- reserved key: "cfg:s" (JSON_KEY_RESERVED)`)
	rep, _ := dto["syncReport"].(map[string]any)
	if entries, _ := rep["entries"].([]any); dto["syncReportStatus"] != "recorded" || len(entries) != 4 {
		t.Fatalf("json = %v", dto)
	}
}

// Failed reports read in 5 and 6 as in 3 and 4.
func TestSyncReportV5V6FailedReads3961(t *testing.T) {
	for _, v := range []int{5, 6} {
		for _, code := range []string{"OWNER_LIMIT_REACHED", "SYNC_FAILED", "BAD_USER_INPUT"} {
			t.Run("v"+strconv.Itoa(v)+" "+code, func(t *testing.T) {
				text, dto := renderSyncReport(t, v3Report(v, "failed", "", code))
				wantContains(t, text, "sync: last sync failed ("+code+")")
				if dto["syncReportStatus"] != "recorded" {
					t.Errorf("syncReportStatus = %v", dto["syncReportStatus"])
				}
			})
		}
	}
}

// Controls: a kind or code outside the version that introduced it, or paired
// with the wrong kind, leaves the whole report unavailable; version 8 is unknown.
func TestSyncReportV5V6VocabularyClosed3961(t *testing.T) {
	for _, v := range []int{1, 2, 3, 4} {
		t.Run("instruction_placement in v"+strconv.Itoa(v), func(t *testing.T) {
			wantUnavailable(t, v3Report(v, "partial", v5RoleEntry, ""))
		})
	}
	for _, v := range []int{1, 2, 3, 4, 5} {
		t.Run("spec_placement in v"+strconv.Itoa(v), func(t *testing.T) {
			wantUnavailable(t, v3Report(v, "partial", v6SpecEntry, ""))
		})
	}
	wantUnavailable(t, v3Report(8, "partial", v6SpecEntry, ""))
	prefix := `{"kind":"protected","loc":"DO_NOT_PRINT","code":"PROTECTED_LOC"},`
	for name, raw := range map[string]string{
		"spec_placement with an instruction code":     v3Report(6, "partial", prefix+v6SpecBadCode, ""),
		"instruction_placement with the spec code":    v3Report(6, "partial", prefix+`{"kind":"instruction_placement","loc":"DO_NOT_PRINT","code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}`, ""),
		"SPEC_NOT_ALLOWED on protected":               v3Report(6, "partial", prefix+`{"kind":"protected","loc":"DO_NOT_PRINT","code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}`, ""),
		"INSTRUCTION_ROLE_INVALID on reserved_key":    v3Report(5, "partial", prefix+`{"kind":"reserved_key","loc":"DO_NOT_PRINT","code":"INSTRUCTION_ROLE_INVALID"}`, ""),
		"SPEC_NOT_ALLOWED as a report code":           v3Report(6, "failed", "", "SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"),
		"INSTRUCTION_ROLE_INVALID as a report code":   v3Report(5, "failed", "", "INSTRUCTION_ROLE_INVALID"),
		"unknown kind in v6":                          v3Report(6, "partial", prefix+`{"kind":"FUTURE_KIND","loc":"DO_NOT_PRINT","code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}`, ""),
		"INSTRUCTION_NOT_IN_SYSTEM_MEMORY in v4 kind": v3Report(4, "partial", prefix+`{"kind":"reserved_key","loc":"DO_NOT_PRINT","code":"INSTRUCTION_NOT_IN_SYSTEM_MEMORY"}`, ""),
	} {
		t.Run(name, func(t *testing.T) { wantUnavailable(t, raw) })
	}
}
