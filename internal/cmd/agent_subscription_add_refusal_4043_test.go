package cmd

import (
	"strings"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// hadron-cli#4043: `agent subscription add` classifies a coded refusal at the
// field of the mutation that ANSWERED (the successor, or the legacy one after
// the unknown-field fallback). A refusal at the answering field is final and
// keeps its mapped exit; an error below that field came after the write
// committed and stays an unknown outcome (exit 7); a path naming the OTHER
// mutation is neither.
func subscribeDoor4043() grantDoor3645 { return grantDoors3645()[3] }

func codedAt4043(code string, path ...string) string {
	p := ""
	if len(path) > 0 {
		p = `,"path":["` + strings.Join(path, `","`) + `"]`
	}
	return `{"errors":[{"message":"refused: ` + code + `"` + p + `,"extensions":{"code":"` + code + `"}}],"data":null}`
}

func TestSubscribeAddCodedRefusalAtTheSuccessorField4043(t *testing.T) {
	d := subscribeDoor4043()
	for name, tc := range map[string]struct {
		resp string
		exit int
	}{
		"forbidden, field path":      {codedAt4043("FORBIDDEN", d.field), exitcode.Forbidden},
		"bad input, field path":      {codedAt4043("BAD_USER_INPUT", d.field), exitcode.Usage},
		"forbidden, no path":         {codedAt4043("FORBIDDEN"), exitcode.Forbidden},
		"below the field stays open": {codedAt4043("BAD_USER_INPUT", d.field, "grantRequests"), exitcode.Unavailable},
		"internal error stays open":  {codedAt4043("INTERNAL_SERVER_ERROR", d.field), exitcode.Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			text, ops, err := d.run(t, map[string]string{d.successor: tc.resp}, false)
			if err == nil || exitCodeFor(err) != tc.exit || len(ops) != 1 {
				t.Fatalf("exit=%d want %d, err=%v ops=%v out=%q", exitCodeFor(err), tc.exit, err, ops, text)
			}
			if tc.exit != exitcode.Unavailable && strings.Contains(err.Error(), "outcome unknown") {
				t.Errorf("a refusal must not read as an unknown outcome: %v", err)
			}
			if tc.exit == exitcode.Unavailable && !strings.Contains(err.Error(), "outcome unknown") {
				t.Errorf("an error below the field must read as unknown: %v", err)
			}
		})
	}
}

// The legacy fallback keeps its own field: a refusal at createAgentOrgGrant is
// final, one below it is unknown, and the SUCCESSOR's name on a legacy answer is
// not the answering field.
func TestSubscribeAddLegacyFallbackClassifiesAtItsOwnField4043(t *testing.T) {
	d := subscribeDoor4043()
	for name, tc := range map[string]struct {
		resp string
		exit int
	}{
		"refusal at the legacy field": {codedAt4043("FORBIDDEN", "createAgentOrgGrant"), exitcode.Forbidden},
		"below the legacy field":      {codedAt4043("BAD_USER_INPUT", "createAgentOrgGrant", "agentId"), exitcode.Unavailable},
		"the successor's name":        {codedAt4043("FORBIDDEN", d.field), exitcode.Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			_, ops, err := d.run(t, map[string]string{d.successor: unknownField3645(d.field), d.legacy: tc.resp}, false)
			if err == nil || exitCodeFor(err) != tc.exit || strings.Join(ops, ",") != d.successor+","+d.legacy {
				t.Fatalf("exit=%d want %d, err=%v ops=%v", exitCodeFor(err), tc.exit, err, ops)
			}
		})
	}
}
