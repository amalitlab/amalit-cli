package memory

import "testing"

// hadron-cli#4011: Git-sync report version 7 (cor:int:010:01; produced by hadron-server#6780,
// step 1 of #6248). Version 7 is version 6 plus the entry code SPEC_NOT_ALLOWED_IN_MEMORY for the
// existing kind `spec_placement` (a spec refused in a memory that is part of an App, or in a
// personal or private memory). Version 6's codes stay closed: the new code in a version 6 report
// reads unavailable. Helpers are those of syncreport_v3_3506_test.go.

const (
	v7SpecEntry      = `{"kind":"spec_placement","loc":"spec:d","code":"SPEC_NOT_ALLOWED_IN_MEMORY"}`
	v7AgentSpecEntry = `{"kind":"spec_placement","loc":"spec:c","code":"SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"}`
)

// A stored version 7 report with the new code renders it, in the table and in --json.
func TestSyncReportV7RendersSpecNotAllowedInMemory4011(t *testing.T) {
	text, dto := renderSyncReport(t, v3Report(7, "partial", v7SpecEntry, ""))
	wantContains(t, text,
		"sync: last sync committed with 1 file(s) skipped or held",
		`- spec placement: "spec:d" (SPEC_NOT_ALLOWED_IN_MEMORY)`)
	rep, _ := dto["syncReport"].(map[string]any)
	if dto["syncReportStatus"] != "recorded" || rep == nil || rep["version"] != float64(7) {
		t.Fatalf("json = %v", dto)
	}
	entries, _ := rep["entries"].([]any)
	e, _ := entries[0].(map[string]any)
	if len(entries) != 1 || e["kind"] != "spec_placement" || e["loc"] != "spec:d" || e["code"] != "SPEC_NOT_ALLOWED_IN_MEMORY" {
		t.Errorf("--json entries = %v", entries)
	}
}

// Version 7 is version 6 plus its addition: the Agent-memory code and every older kind still read.
func TestSyncReportV7CarriesVersion6AndOlderEntries4011(t *testing.T) {
	text, dto := renderSyncReport(t, v3Report(7, "partial",
		`{"kind":"protected","loc":"a:b","code":"PROTECTED_LOC"},`+
			`{"kind":"attestation_refused","loc":"c:d","code":"AUTHOR_TASK_BROKEN"},`+
			`{"kind":"oversize","loc":"big:node","code":"NODE_CONTENT_TOO_LARGE"},`+
			v4ReservedEntry+","+v5RoleEntry+","+v7AgentSpecEntry+","+v7SpecEntry, ""))
	wantContains(t, text,
		"7 file(s) skipped or held",
		`- protected: "a:b" (PROTECTED_LOC)`,
		`- attestation refused: "c:d" (AUTHOR_TASK_BROKEN)`,
		`- too large: "big:node" (NODE_CONTENT_TOO_LARGE)`,
		`- reserved key: "cfg:settings" (JSON_KEY_RESERVED)`,
		`- instruction placement: "inst:a" (INSTRUCTION_ROLE_INVALID)`,
		`- spec placement: "spec:c" (SPEC_NOT_ALLOWED_IN_AGENT_MEMORY)`,
		`- spec placement: "spec:d" (SPEC_NOT_ALLOWED_IN_MEMORY)`)
	rep, _ := dto["syncReport"].(map[string]any)
	entries, _ := rep["entries"].([]any)
	if dto["syncReportStatus"] != "recorded" || len(entries) != 7 {
		t.Fatalf("json = %v", dto)
	}
	for i, want := range [][3]string{
		{"protected", "a:b", "PROTECTED_LOC"},
		{"attestation_refused", "c:d", "AUTHOR_TASK_BROKEN"},
		{"oversize", "big:node", "NODE_CONTENT_TOO_LARGE"},
		{"reserved_key", "cfg:settings", "JSON_KEY_RESERVED"},
		{"instruction_placement", "inst:a", "INSTRUCTION_ROLE_INVALID"},
		{"spec_placement", "spec:c", "SPEC_NOT_ALLOWED_IN_AGENT_MEMORY"},
		{"spec_placement", "spec:d", "SPEC_NOT_ALLOWED_IN_MEMORY"},
	} {
		e, _ := entries[i].(map[string]any)
		if e["kind"] != want[0] || e["loc"] != want[1] || e["code"] != want[2] {
			t.Errorf("--json entries[%d] = %v, want %v", i, e, want)
		}
	}
}

// Failed reports read in 7 as in 3 to 6.
func TestSyncReportV7FailedReads4011(t *testing.T) {
	for _, code := range []string{"OWNER_LIMIT_REACHED", "SYNC_FAILED", "BAD_USER_INPUT"} {
		t.Run(code, func(t *testing.T) {
			text, dto := renderSyncReport(t, v3Report(7, "failed", "", code))
			wantContains(t, text, "sync: last sync failed ("+code+")")
			if dto["syncReportStatus"] != "recorded" {
				t.Errorf("syncReportStatus = %v", dto["syncReportStatus"])
			}
		})
	}
}

// Controls: the new code outside version 7, on another kind, or as a report code leaves the whole
// report unavailable, and version 8 is unknown.
func TestSyncReportV7VocabularyClosed4011(t *testing.T) {
	for _, v := range []int{1, 2, 3, 4, 5, 6} {
		wantUnavailable(t, v3Report(v, "partial", v7SpecEntry, ""))
	}
	wantUnavailable(t, v3Report(8, "partial", v7SpecEntry, ""))
	prefix := `{"kind":"protected","loc":"DO_NOT_PRINT","code":"PROTECTED_LOC"},`
	for name, raw := range map[string]string{
		"new code on protected":              v3Report(7, "partial", prefix+`{"kind":"protected","loc":"DO_NOT_PRINT","code":"SPEC_NOT_ALLOWED_IN_MEMORY"}`, ""),
		"new code on instruction_placement":  v3Report(7, "partial", prefix+`{"kind":"instruction_placement","loc":"DO_NOT_PRINT","code":"SPEC_NOT_ALLOWED_IN_MEMORY"}`, ""),
		"new code as a report code":          v3Report(7, "failed", "", "SPEC_NOT_ALLOWED_IN_MEMORY"),
		"instruction code on spec_placement": v3Report(7, "partial", prefix+`{"kind":"spec_placement","loc":"DO_NOT_PRINT","code":"INSTRUCTION_ROLE_INVALID"}`, ""),
	} {
		t.Run(name, func(t *testing.T) { wantUnavailable(t, raw) })
	}
}
