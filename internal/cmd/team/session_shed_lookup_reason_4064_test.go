package team

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// hadron-cli#4064 (blind F4): the documented limits of workerLookupReason that the command-level tests cannot reach.
func TestWorkerLookupReasonPromisesARetryOnlyWhereItIsSafe4064(t *testing.T) {
	timeout := workerLookupReason(fmt.Errorf("Post: %w", context.DeadlineExceeded))
	if !strings.Contains(timeout, "timed out") || !strings.Contains(timeout, "safe to retry") {
		t.Errorf("a timeout is named and retryable: %q", timeout)
	}
	cancelled := workerLookupReason(fmt.Errorf("Post: %w", context.Canceled))
	if strings.Contains(cancelled, "safe to retry") {
		t.Errorf("a request this command cancelled promises no retry: %q", cancelled)
	}
	if !strings.Contains(cancelled, "canceled") {
		t.Errorf("a cancelled lookup says it was canceled, not that an answer was unusable: %q", cancelled)
	}
	if !strings.HasPrefix(cancelled, "the worker lookup failed (") {
		t.Errorf("a cancelled lookup is still named a failed lookup: %q", cancelled)
	}
}

func TestValidServerCodeIsAWholeBoundedIdentifier4064(t *testing.T) {
	for code, want := range map[string]bool{
		"":                      false,
		"TEAM_READ_BUSY":        true,
		"not_found":             true,
		"Forbidden":             true,
		"two words":             false,
		"a.b":                   false,
		strings.Repeat("A", 64): true,
		strings.Repeat("A", 65): false,
		"CODE\nwith a newline":  false,
		"é":                     false,
	} {
		if got := validServerCode(code); got != want {
			t.Errorf("validServerCode(%q) = %v, want %v", code, got, want)
		}
	}
}
