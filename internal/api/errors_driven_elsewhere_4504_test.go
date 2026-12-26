package api

import (
	"errors"
	"fmt"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

func drivenElsewhereGQLError(code string, ext map[string]any) error {
	e := map[string]any{"code": code}
	for k, v := range ext {
		e[k] = v
	}
	return &gqlerror.Error{Message: "m", Extensions: e}
}

// cli#4504: the payload readers of a SESSION_DRIVEN_ELSEWHERE refusal, pinned on their own (amalit-server#8433).
func TestResumeDrivenElsewhere4504(t *testing.T) {
	full := drivenElsewhereGQLError("SESSION_DRIVEN_ELSEWHERE", map[string]any{"drivenFrom": "host-a", "lastSeenAt": "2026-12-25T07:00:00.000Z"})
	for _, tc := range []struct {
		name   string
		err    error
		ok     bool
		driver string
		seen   string
	}{
		{"nil", nil, false, "", ""},
		{"another code", drivenElsewhereGQLError("RESUME_REFUSED", map[string]any{"drivenFrom": "host-a"}), false, "", ""},
		{"both fields", full, true, "host-a", "2026-12-25T07:00:00.000Z"},
		{"wrapped", fmt.Errorf("resume: %w", full), true, "host-a", "2026-12-25T07:00:00.000Z"},
		{"in a list", gqlerror.List{drivenElsewhereGQLError("X", nil).(*gqlerror.Error), full.(*gqlerror.Error)}, true, "host-a", "2026-12-25T07:00:00.000Z"},
		{"fields missing", drivenElsewhereGQLError("SESSION_DRIVEN_ELSEWHERE", nil), true, "", ""},
		{"fields not strings", drivenElsewhereGQLError("SESSION_DRIVEN_ELSEWHERE", map[string]any{"drivenFrom": 7, "lastSeenAt": []string{"x"}}), true, "", ""},
		{"not a graphql error", errors.New("boom"), false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := ResumeDrivenElsewhere(tc.err)
			if ok != tc.ok || d.DrivenFrom != tc.driver || d.LastSeenAt != tc.seen {
				t.Errorf("got (%+v, %v), want (%q, %q, %v)", d, ok, tc.driver, tc.seen, tc.ok)
			}
			det := DrivenElsewhereDetails(tc.err)
			if (det != nil) != tc.ok {
				t.Fatalf("details = %v, want non-nil only for the refusal (%v)", det, tc.ok)
			}
			if det != nil {
				if det["code"] != "SESSION_DRIVEN_ELSEWHERE" {
					t.Errorf("code = %v", det["code"])
				}
				if v, has := det["drivenFrom"]; has != (tc.driver != "") || (has && v != tc.driver) {
					t.Errorf("drivenFrom in details = %v (%v), want %q", v, has, tc.driver)
				}
				if v, has := det["lastSeenAt"]; has != (tc.seen != "") || (has && v != tc.seen) {
					t.Errorf("lastSeenAt in details = %v (%v), want %q", v, has, tc.seen)
				}
			}
		})
	}
}
