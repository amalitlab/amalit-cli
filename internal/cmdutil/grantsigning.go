package cmdutil

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// The grant signing request's DTO, its URL-safety check and its error mapping,
// shared by `team grant ...` (a worker asks for a signature) and `secret client
// issue` (a person asks for their own). Nothing here signs or activates a grant
// (cor:acl:140:07: a person signs, on the ceremony page), and the CLI never
// builds or rewrites the ceremony URL.

// ErrNoSigningRequest is a mutation that answered null where it must answer a
// request: a malformed server answer, reported as one rather than dereferenced.
var ErrNoSigningRequest = errors.New("server returned no signing request")

// grantSigningFields are the schema names a grant-signing operation can be
// refused by when the server has no signing surface (its switch off, or older).
var grantSigningFields = []string{
	"createGrant", "CreateGrantInput", "requestGrantSignature", "withdrawGrantSigningRequest",
	"grantSigningRequest", "GrantSigningRequest", "GrantSigningRequestState",
}

// MapGrantSigningError is api.MapErrorKeepingCode, except that a server whose
// every error is a missing signing name gets its own sentence: the generic
// skew advice (upgrade) is wrong where signing is simply not offered. A mixed
// envelope (a missing name beside a real refusal) is not swallowed.
func MapGrantSigningError(err error) error {
	if errors.Is(err, ErrNoSigningRequest) {
		return exitcode.Newf(exitcode.Error, "server returned no signing request")
	}
	if api.IsGraphQLValidationOnlyFor(err, grantSigningFields...) {
		return api.WithServerCode(exitcode.Newf(exitcode.Usage, "this server does not offer grant requests and grant signing"), err)
	}
	return GrantLimitRemedy(api.MapErrorKeepingCode(err), err)
}

// GrantLimitReachedMessage is what a command prints when the server refuses a new
// grant (or a secret read client, which is a grant) with GRANT_LIMIT_REACHED
// (cli#4463; cor:acl:140:01, :05): the pending-grant cap, cleared by freeing a slot.
// The server's text is deliberately unspecific, so this says neither how many
// grants are waiting nor whether the requester's own queue or the App's is full:
// the CLI does not guess what the server leaves unsaid, and never repeats a number
// the server's text happens to carry.
const GrantLimitReachedMessage = "too many grants are waiting to be signed: withdraw a pending grant you requested " +
	"(amalit team grant withdraw <grant-id>), or wait for one to be signed or to expire, then try again"

// GrantLimitRemedy replaces the message of a mapped GRANT_LIMIT_REACHED refusal
// with GrantLimitReachedMessage. The exit class stays the mapped one (the row in
// api.errors: a conflict, 5) and the server code is kept for --json. Any other
// error, and an internal fault riding the same envelope, comes back as it was.
func GrantLimitRemedy(mapped, raw error) error {
	if mapped == nil || !api.HasErrorCode(raw, "GRANT_LIMIT_REACHED") {
		return mapped
	}
	if _, fault := api.InternalFaultOf(mapped); fault {
		return mapped
	}
	return api.WithServerCode(exitcode.Newf(exitcode.FromError(mapped), "%s", GrantLimitReachedMessage), raw)
}

// grantSelectionFields are the schema names a selection operation can be refused
// by when the server has no selection signing (older than hadron-server#5001,
// or signing switched off).
var grantSelectionFields = []string{
	"requestGrantSelectionSignature", "withdrawGrantSigningSelection",
	"grantSigningSelection", "GrantSigningSelection", "GrantSigningSelectionState",
}

// MapGrantSelectionError is MapGrantSigningError for the selection operations. A
// server that lacks them may still offer one-grant signing, so it gets its own
// sentence. A refusal keeps the server's code in the text, followed by the
// extensions the issue names (grantRef, reason, cap, state); the same values go
// to the --json envelope. A grantRef is shown only when it is one of supplied:
// no refusal echoes a ref the caller did not pass.
func MapGrantSelectionError(err error, supplied []string) error {
	if api.IsGraphQLValidationOnlyFor(err, grantSelectionFields...) {
		return api.WithServerCode(exitcode.Newf(exitcode.Usage, "this server does not offer signing a selection of grants"), err)
	}
	mapped := MapGrantSigningError(err)
	code := api.ServerCodeOf(err)
	// A server fault is not a refusal: its curated message stays as it is.
	if _, fault := api.InternalFaultOf(mapped); fault || mapped == nil || code == "" {
		return mapped
	}
	details := map[string]any{}
	parts := []string{code}
	if ref, ok := api.ExtensionString(err, "grantRef"); ok && slices.Contains(supplied, ref) {
		details["grantRef"] = ref
	}
	for _, key := range []string{"reason", "state"} {
		if v, ok := api.ExtensionString(err, key); ok {
			details[key] = v
		}
	}
	if n, ok := api.ExtensionInt(err, "cap"); ok {
		details["cap"] = n
	}
	for _, key := range []string{"grantRef", "reason", "cap", "state"} {
		if v, ok := details[key]; ok {
			parts = append(parts, key+": "+output.SafeCell(fmt.Sprint(v)))
		}
	}
	if len(details) == 0 {
		details = nil
	}
	return &grantSelectionRefusal{error: mapped, suffix: " (" + strings.Join(parts, "; ") + ")", details: details}
}

// grantSelectionRefusal adds the code and extensions to a mapped refusal. Unwrap
// keeps the exit code and the server code readable through it.
type grantSelectionRefusal struct {
	error
	suffix  string
	details map[string]any
}

func (e *grantSelectionRefusal) Error() string { return e.error.Error() + e.suffix }
func (e *grantSelectionRefusal) Unwrap() error { return e.error }

// RefusalExtensions is the --json error envelope's `extensions` (nil for none).
func (e *grantSelectionRefusal) RefusalExtensions() map[string]any { return e.details }

// GrantSigningRequestDTO is the stable --json shape of a grant signing request.
type GrantSigningRequestDTO struct {
	ID             string                   `json:"id"`
	GrantID        string                   `json:"grantId"`
	Version        int                      `json:"version"`
	TermsHash      string                   `json:"termsHash"`
	PayloadVersion string                   `json:"payloadVersion"`
	State          string                   `json:"state"`
	RequestedBy    GrantSigningRequesterDTO `json:"requestedBy"`
	CreatedAt      string                   `json:"createdAt"`
	ExpiresAt      string                   `json:"expiresAt"`
	EndedAt        *string                  `json:"endedAt"`
	LastRefusedAt  *string                  `json:"lastRefusedAt"` // latest observed refused signing attempt; null = none observed (cli#2727)
	CeremonyURL    string                   `json:"ceremonyUrl"`
}

// GrantSigningRequesterDTO names who asked for the signature.
type GrantSigningRequesterDTO struct {
	UserID    *string `json:"userId"`
	AppID     *string `json:"appId"`
	WorkerID  *string `json:"workerId"`
	SessionID *string `json:"sessionId"`
}

// GrantSigningRequestFrom copies the generated fields into the stable DTO.
func GrantSigningRequestFrom(r *gen.TeamGrantSigningRequestFields) GrantSigningRequestDTO {
	d := GrantSigningRequestDTO{
		ID: r.Id, GrantID: r.GrantId, Version: r.Version, TermsHash: r.TermsHash, PayloadVersion: r.PayloadVersion,
		State: string(r.State), CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, EndedAt: r.EndedAt, LastRefusedAt: r.LastRefusedAt, CeremonyURL: r.CeremonyUrl,
	}
	if rb := r.RequestedBy; rb != nil {
		d.RequestedBy = GrantSigningRequesterDTO{rb.UserId, rb.AppId, rb.WorkerId, rb.SessionId}
	}
	return d
}

// UnsafeForTerminal reports a character that could act on a terminal when
// printed: C0, DEL and C1 controls (Cc), format characters (Cf) and the line
// and paragraph separators (Zl, Zp).
func UnsafeForTerminal(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return true
		}
	}
	return false
}

// DashOrCell prints a nullable cell neutralised, or a dash for none.
func DashOrCell(p *string) string {
	if p == nil {
		return "—"
	}
	return output.SafeCell(*p)
}

// CeremonyURLRefusal is the text-mode refusal for a ceremony URL that could act
// on a terminal: the URL is never rewritten, so text refuses and --json carries it.
func CeremonyURLRefusal() error {
	return exitcode.Newf(exitcode.Error, "the ceremony URL contains control or format characters and is not printed as text; use --json to read it exactly")
}
