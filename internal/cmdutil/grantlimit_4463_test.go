package cmdutil

import (
	"errors"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

func grantRefusal4463(code string) error {
	return gqlerror.List{{Message: "Too many grants (50 of 50)", Extensions: map[string]any{"code": code}}}
}

// GrantLimitRemedy rewrites only a mapped GRANT_LIMIT_REACHED refusal (cli#4463).
func TestGrantLimitRemedy4463(t *testing.T) {
	raw := grantRefusal4463("GRANT_LIMIT_REACHED")

	got := GrantLimitRemedy(api.MapErrorKeepingCode(raw), raw)
	if exitcode.FromError(got) != exitcode.Conflict || got.Error() != GrantLimitReachedMessage {
		t.Errorf("exit %d message %q", exitcode.FromError(got), got)
	}
	if api.ServerCodeOf(raw) != "GRANT_LIMIT_REACHED" {
		t.Fatal("test input has no code")
	}
	var coded interface{ ServerCode() string }
	if !errors.As(got, &coded) || coded.ServerCode() != "GRANT_LIMIT_REACHED" {
		t.Error("the server code was dropped from the remedy error")
	}

	// Another refusal, a nil error and an internal fault riding the same envelope are not rewritten.
	other := grantRefusal4463("GRANT_NOT_PENDING")
	if m := api.MapErrorKeepingCode(other); GrantLimitRemedy(m, other) != m {
		t.Error("a different code was rewritten")
	}
	if GrantLimitRemedy(nil, raw) != nil {
		t.Error("nil was not kept")
	}
	fault := api.NewInternalFaultError("req-1", raw)
	if got := GrantLimitRemedy(fault, raw); got != fault || strings.Contains(got.Error(), "withdraw") {
		t.Errorf("an internal fault was rewritten as a refusal: %v", got)
	}
}
