package api

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"

	"github.com/vektah/gqlparser/v2/gqlerror"
)

// AuthoringAttestationDetails curates the four typed refusals. Anything except
// an exact READABLE projection is concealed, even if a server supplies fields.
func AuthoringAttestationDetails(err error) map[string]any {
	var readable map[string]any
	for _, e := range graphQLErrors(err) {
		switch extensionCode(e) {
		case "AUTHORING_ATTESTATION_MISSING", "AUTHORING_ATTESTATION_WRONG_TASK", "AUTHORING_ATTESTATION_STALE", "AUTHOR_TASK_BROKEN":
		default:
			continue
		}
		out := map[string]any{"code": extensionCode(e), "taskAccess": "UNAVAILABLE"}
		if access, ok := e.Extensions["taskAccess"].(string); !ok || access != "READABLE" {
			return out
		}
		out["taskAccess"] = "READABLE"
		for _, k := range []string{"task", "taskId"} {
			out[k] = nil
			if s, ok := e.Extensions[k].(string); ok {
				out[k] = s
			}
		}
		out["taskRevision"] = authoringRevision(e.Extensions["taskRevision"])
		out["load"] = nil
		if load, ok := e.Extensions["load"].(map[string]any); ok {
			fields := map[string]any{}
			for _, k := range []string{"graphql", "mcp", "cli"} {
				fields[k] = nil
				if s, ok := load[k].(string); ok {
					fields[k] = s
				}
			}
			out["load"] = fields
		}
		if readable == nil {
			readable = out
		}
	}
	return readable
}

// ClaimRefusalCode names the server's refusal of a write's task claim, or its
// lack of one: the authoring check's four codes and hadron-server#6623's three
// (cor:dmo:060:16). Empty for every other error.
func ClaimRefusalCode(err error) string {
	for _, e := range graphQLErrors(err) {
		switch code := extensionCode(e); code {
		case "TASK_USED_REQUIRED", "TASK_USED_NOT_IN_LIST", "TASK_USED_NONE_NEEDS_REASON",
			"AUTHORING_ATTESTATION_MISSING", "AUTHORING_ATTESTATION_WRONG_TASK", "AUTHORING_ATTESTATION_STALE", "AUTHOR_TASK_BROKEN":
			return code
		}
	}
	return ""
}

type claimReasonKey struct{}

// WithClaimReason marks the free text of this context's claim, so that a server
// error quoting it is shown without it (cli#3749).
func WithClaimReason(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, claimReasonKey{}, reason)
}

// hideClaimReason takes the claim's reason out of the server's messages. Only
// GraphQL's own refusal of a variable repeats it ("got invalid value { task:
// "none", reason: "…" }", what a server without the field answers), always as a
// JSON string, so that quoted form is what is replaced. A body that did not parse
// arrives as one message holding raw JSON, where the form is escaped once more.
func hideClaimReason(ctx context.Context, list gqlerror.List) {
	reason, _ := ctx.Value(claimReasonKey{}).(string)
	if reason == "" {
		return
	}
	quoted := jsString(reason)
	escaped := jsString(quoted)
	hide := strings.NewReplacer(escaped[1:len(escaped)-1], "(the reason is not shown)", quoted, "(the reason is not shown)")
	for _, e := range list {
		if e != nil {
			e.Message = hide.Replace(e.Message)
		}
	}
}

// jsString is s as JavaScript's JSON.stringify writes it: Go's encoder also
// escapes <, >, & and the two line separators.
func jsString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.NewReplacer(`\\`, `\\`, `\u2028`, "\u2028", `\u2029`, "\u2029").Replace(strings.TrimSuffix(b.String(), "\n"))
}

type attestationCause struct{ presentation, cause error }

func (e *attestationCause) Error() string   { return e.presentation.Error() }
func (e *attestationCause) Unwrap() []error { return []error{e.presentation, e.cause} }

// WithAuthoringAttestationCause retains recovery fields across an existing
// partial-write error without changing its message or exit classification.
// Unrelated errors retain their exact original wrapper and output behavior.
func WithAuthoringAttestationCause(presentation, cause error) error {
	if presentation == nil || AuthoringAttestationDetails(cause) == nil {
		return presentation
	}
	return &attestationCause{presentation: presentation, cause: cause}
}

// Error extensions decode numbers as float64. Canonicalize GraphQL integers so
// a large revision never becomes an unparseable scientific-notation CLI hint.
func authoringRevision(value any) any {
	var n int64
	switch v := value.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < math.MinInt32 || v > math.MaxInt32 {
			return nil
		}
		n = int64(v)
	case json.Number:
		var err error
		n, err = v.Int64()
		if err != nil {
			return nil
		}
	default:
		return nil
	}
	if n < math.MinInt32 || n > math.MaxInt32 {
		return nil
	}
	return n
}
