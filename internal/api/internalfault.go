package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
)

// InternalServerErrorCode is the one generic code the server attaches to an
// internal fault (cor:api:260:01, hadron-server#2486). The fault's detail stays
// in the server log under the request id; a client keys on this code and the
// id, never on the text, and never echoes what the server wrote.
const InternalServerErrorCode = "INTERNAL_SERVER_ERROR"

// requestIDHeader carries the same id on every HTTP response.
const requestIDHeader = "X-Request-Id"

// requestIDPattern bounds what may be printed as a request id. The server mints
// a UUIDv4, but the id arrives from the network and lands in a terminal and in
// --json: anything outside this shape is treated as absent, never echoed.
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// SanitizeRequestID returns id when it is safe to print, else "".
func SanitizeRequestID(id string) string {
	id = strings.TrimSpace(id)
	if requestIDPattern.MatchString(id) {
		return id
	}
	return ""
}

var canonicalUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// CanonicalRequestUUID returns id when it is a canonical 36-character UUID, else
// "". Stricter than SanitizeRequestID on purpose: it is for responses that do
// not come from Hadron (cli#3855).
func CanonicalRequestUUID(id string) string {
	id = strings.TrimSpace(id)
	if canonicalUUIDPattern.MatchString(id) {
		return id
	}
	return ""
}

// InternalFaultMessage is the one sentence the CLI writes for an internal
// fault. There is no blank placeholder when the id is absent.
func InternalFaultMessage(requestID string) string {
	if requestID == "" {
		return "the server hit an internal error; no request id was returned"
	}
	return "the server hit an internal error (request id: " + requestID + "); report this id when you ask for help"
}

// InternalFault is the additive detail an internal-fault error carries.
type InternalFault struct {
	ServerCode string
	RequestID  string
	// Mutation is true when the failed request was a SENT mutation: the server
	// may have stored the write before it failed (cor:api:260:01 promises
	// nothing either way), so its outcome is unknown (cli#4300).
	Mutation bool
}

// OutcomeUnknownSentence is added to an internal fault's message after a sent
// mutation (cli#4300).
const OutcomeUnknownSentence = "the write may have been applied: verify the current state before retrying"

// OutcomeUnknownNote is OutcomeUnknownSentence for a line of its own (a stderr
// line, or after an HTTP body): capitalised, since nothing precedes it.
var OutcomeUnknownNote = strings.ToUpper(OutcomeUnknownSentence[:1]) + OutcomeUnknownSentence[1:]

// sentMutationError marks an error that ended a request whose document was a
// mutation. MakeRequest attaches it to an internal fault only, so no other
// failure changes shape; NewInternalFaultError reads it off the cause chain.
type sentMutationError struct{ err error }

func (e *sentMutationError) Error() string { return e.err.Error() }
func (e *sentMutationError) Unwrap() error { return e.err }

// isSentMutation reports whether err carries the sent-mutation mark.
func isSentMutation(err error) bool {
	var sent *sentMutationError
	return errors.As(err, &sent)
}

// markSentMutation wraps err when it is an internal fault on a mutation document.
func markSentMutation(doc string, err error) error {
	if err == nil || !DocumentHasMutation(doc) {
		return err
	}
	if _, ok := classifyInternalFault(err); !ok {
		return err
	}
	return &sentMutationError{err: err}
}

// IsInternalFaultOnWrite reports whether err is an internal fault that ended a
// sent mutation, so a command that words its own unknown outcome takes the same
// branch as the shared message (cli#4300). Exit stays 1.
func IsInternalFaultOnWrite(err error) bool {
	f, ok := InternalFaultOf(err)
	return ok && f.Mutation
}

// IsUnknownOutcome reports whether a failed sent write may have committed: no
// answer arrived (exit 7) or the server answered with an internal fault on a
// mutation. The one predicate every command shares for "check before retrying"
// (cli#4331); the exit code is not changed by it.
func IsUnknownOutcome(err error) bool {
	return err != nil && (exitcode.FromError(err) == exitcode.Unavailable || IsInternalFaultOnWrite(err))
}

// UnknownOutcomeCause is err's text for a command that words its own unknown
// outcome around it. A marked internal fault already ends with the shared
// "may have been applied" sentence; the command's own recovery step replaces
// it, so the unmarked fault message is used and the claim is made once. Every
// other error keeps its text. Any wrapper text a mapper put around a marked
// fault is discarded with the shared sentence (no current caller adds one). Wrap the result with KeepingCause so serverCode
// and requestId stay on the chain.
func UnknownOutcomeCause(err error) string {
	if f, ok := InternalFaultOf(err); ok && f.Mutation {
		return InternalFaultMessage(f.RequestID)
	}
	return err.Error()
}

type internalFaultError struct {
	fault InternalFault
	err   error
}

func (e *internalFaultError) Error() string {
	if e.fault.Mutation {
		return InternalFaultMessage(e.fault.RequestID) + "; " + OutcomeUnknownSentence
	}
	return InternalFaultMessage(e.fault.RequestID)
}
func (e *internalFaultError) Unwrap() error { return e.err }

// NewInternalFaultError builds the exit-1 error for an internal fault. The
// message is CLI-written; cause stays on the chain for errors.As readers but is
// never rendered.
func NewInternalFaultError(requestID string, cause error) error {
	return exitcode.New(exitcode.Error, &internalFaultError{
		fault: InternalFault{ServerCode: InternalServerErrorCode, RequestID: SanitizeRequestID(requestID), Mutation: isSentMutation(cause)},
		err:   cause,
	})
}

// FaultOnly returns a copy of err's internal-fault detail with no cause chain
// behind it (nil when err is not a fault), for a command that must not keep the
// raw error reachable (it may quote a value the command redacts) yet still owes
// the --json envelope its serverCode and requestId: KeepingCause(rebuilt,
// FaultOnly(err)) (cli#4331).
func FaultOnly(err error) error {
	f, ok := InternalFaultOf(err)
	if !ok {
		return nil
	}
	return exitcode.New(exitcode.Error, &internalFaultError{fault: f})
}

// InternalFaultOf reports the detail of an internal-fault error built by
// NewInternalFaultError (the --json envelope adds it additively).
func InternalFaultOf(err error) (InternalFault, bool) {
	var e *internalFaultError
	if errors.As(err, &e) {
		return e.fault, true
	}
	return InternalFault{}, false
}

// headerRequestIDError carries the X-Request-Id of a failed response along the
// error chain. genqlient's HTTPError and error list carry no headers.
type headerRequestIDError struct {
	id  string
	err error
}

func (e *headerRequestIDError) Error() string { return e.err.Error() }
func (e *headerRequestIDError) Unwrap() error { return e.err }

// withHeaderRequestID attaches the response header's id to an internal-fault
// err (no-op otherwise).
func withHeaderRequestID(err error, h http.Header) error {
	if err == nil || h == nil {
		return err
	}
	id := h.Get(requestIDHeader)
	if id == "" {
		return err
	}
	// Only an internal fault reads the header; every other failure keeps its
	// exact error shape.
	if _, ok := classifyInternalFault(err); !ok {
		return err
	}
	return &headerRequestIDError{id: id, err: err}
}

// classifyInternalFault reports an internal fault on a GraphQL error and the id
// to print. It discriminates on extensions.code alone: never on text, never on
// the HTTP status. The body id (extensions.requestId) beats the header.
func classifyInternalFault(err error) (string, bool) {
	for _, e := range graphQLErrors(err) {
		if extensionCode(e) != InternalServerErrorCode {
			continue
		}
		id, _ := e.Extensions["requestId"].(string)
		if id = SanitizeRequestID(id); id != "" {
			return id, true
		}
		var h *headerRequestIDError
		if errors.As(err, &h) {
			return SanitizeRequestID(h.id), true
		}
		return "", true
	}
	return "", false
}

// plainFaultReadCap bounds how much of a non-2xx plain HTTP body is read to look
// for a fault envelope. A real envelope is tiny; the cap only stops a hostile
// or broken endpoint from being buffered whole.
const plainFaultReadCap = 256 << 10

// OversizedBodyNote stands in for a body the CLI refused to read whole.
const OversizedBodyNote = "(response body too large to show)"

// ErrPlainFaultBodyUnreadable is what the plain-HTTP fault readers return when
// reading the body failed. Callers keep their own status diagnostic and may add
// a note; the underlying read error is never carried (cli#3868).
var ErrPlainFaultBodyUnreadable error = exitcode.New(exitcode.Error, errors.New(UnreadableBodyNote))

// UnreadableBodyNote is the fixed text that stands in for an error response
// body whose read failed (cli#3882).
const UnreadableBodyNote = "the error response body could not be read"

// ReadBoundedBody reads a plain HTTP body, at most plainFaultReadCap bytes. A
// body over the cap returns (nil, true, nil): no prefix is handed back, since
// any prefix could be fault text. A failed read returns
// ErrPlainFaultBodyUnreadable and no bytes (the underlying error is dropped, as
// it can quote a URL).
func ReadBoundedBody(r io.Reader) (body []byte, oversized bool, err error) {
	body, rerr := io.ReadAll(io.LimitReader(r, plainFaultReadCap+1))
	if rerr != nil {
		return nil, false, ErrPlainFaultBodyUnreadable
	}
	if len(body) > plainFaultReadCap {
		return nil, true, nil
	}
	return body, false, nil
}

// ReadPlainHTTPFault reads a non-2xx plain HTTP body (bounded) and returns the
// leading bytes for the caller's own diagnostic (at most keep bytes) and the
// internal-fault error when the body is one (then no bytes).
//
// A body over the cap is never classified and never echoed: the code could sit
// anywhere past the cap, so a marker in the prefix proves nothing (it may be a
// typed refusal quoting the word), and any prefix could be fault text. The
// caller gets OversizedBodyNote instead.
//
// A failed read returns ErrPlainFaultBodyUnreadable and no bytes (callers test
// errors.Is before treating a non-nil error as an internal fault).
func ReadPlainHTTPFault(h http.Header, r io.Reader, keep int) ([]byte, error) {
	return ReadPlainHTTPFaultWith(h, r, keep, SanitizeRequestID)
}

// ReadPlainHTTPFaultWith is ReadPlainHTTPFault with the request-id filter named
// by the caller. A response from object storage is not Hadron's: pass
// CanonicalRequestUUID so a storage-supplied id prints only when it is a UUID
// (Hadron's own are), never a signature-shaped string (cli#3855).
func ReadPlainHTTPFaultWith(h http.Header, r io.Reader, keep int, sanitize func(string) string) ([]byte, error) {
	// Bytes that arrived before a failed read are not a whole body: they are
	// neither classified nor echoed, and the error text is dropped for a fixed one.
	body, oversized, err := ReadBoundedBody(r)
	if err != nil {
		return nil, err
	}
	if oversized {
		return []byte(OversizedBodyNote), nil
	}
	if fault := plainHTTPInternalFault(h, body, sanitize); fault != nil {
		return nil, fault
	}
	if len(body) > keep {
		body = body[:keep]
	}
	return body, nil
}

// PlainHTTPInternalFault inspects a non-2xx plain HTTP body (asset endpoints,
// OAuth) and, when it is an INTERNAL_SERVER_ERROR envelope (or an OAuth
// server_error with request_id), returns the CLI error for it. nil for
// every other body: typed refusals and gateway pages keep their own handling.
func PlainHTTPInternalFault(h http.Header, body []byte) error {
	return plainHTTPInternalFault(h, body, SanitizeRequestID)
}

func plainHTTPInternalFault(h http.Header, body []byte, sanitize func(string) string) error {
	var b map[string]json.RawMessage
	if json.Unmarshal(body, &b) != nil {
		return nil
	}
	// Each field is read on its own and only as a string: a wrongly-typed or
	// out-of-range value (1e1000, an object) is simply absent, and can never
	// fail the whole decode and send a fault body down the raw-diagnostic path.
	str := func(key string) string {
		var v string
		if json.Unmarshal(b[key], &v) != nil {
			return ""
		}
		return v
	}
	if str("code") != InternalServerErrorCode && str("error") != "server_error" {
		return nil
	}
	id := sanitize(str("requestId"))
	if id == "" {
		id = sanitize(str("request_id"))
	}
	if id == "" && h != nil {
		id = sanitize(h.Get(requestIDHeader))
	}
	return NewInternalFaultError(id, nil)
}

type headerCaptureKey struct{}

// headerCapture is filled by the HTTP wrapper with the response headers of the
// request a MakeRequest call is making, so MakeRequest can attach X-Request-Id
// to a failure.
type headerCapture struct{ h http.Header }

// chainedError renders rebuilt but keeps cause on the chain.
type chainedError struct {
	rebuilt error
	cause   error
}

func (e *chainedError) Error() string   { return e.rebuilt.Error() }
func (e *chainedError) Unwrap() []error { return []error{e.rebuilt, e.cause} }

// KeepingCause returns rebuilt (its text and exit code win: it is found first on
// the chain) with cause still reachable by errors.As, so the --json envelope
// reads the fault's serverCode and requestId even though a command re-worded the
// message (cli#4300; flattening with %s or %v dropped both).
func KeepingCause(rebuilt, cause error) error {
	if rebuilt == nil || cause == nil {
		return rebuilt
	}
	return &chainedError{rebuilt: rebuilt, cause: cause}
}
