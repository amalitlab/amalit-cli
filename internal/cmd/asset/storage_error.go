package asset

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/hadron-memory/hadron-cli/internal/api"
)

// storageErrorDetail reads a non-2xx object-storage response and returns the
// internal-fault error when the body is one, otherwise a note (no leading
// newline; withStorageNote joins it) that may follow the status line. A request
// id in a fault envelope prints only when it is a canonical UUID, since this
// response is not Hadron's (cli#3855).
//
// The body is read only to classify it and is never printed: a storage error
// can quote the presigned signature (in the URL, or alone as
// <SignatureProvided>), and redacting URL forms would miss the bare one
// (cli#3855). The one thing echoed is api.OversizedBodyNote, a fixed string
// standing in for a body too large to read (cli#898).
func storageErrorDetail(h http.Header, r io.Reader) (string, error) {
	body, fault := api.ReadPlainHTTPFaultWith(h, r, 0, api.CanonicalRequestUUID)
	if errors.Is(fault, api.ErrPlainFaultBodyUnreadable) {
		// Keep the status line and hint; say only that the body was unreadable.
		return "\n(the error response body could not be read)", nil
	}
	if fault != nil {
		return "", fault
	}
	if string(body) == api.OversizedBodyNote {
		return api.OversizedBodyNote, nil
	}
	return "", nil
}

// withStorageNote appends note to msg on its own line, or returns msg unchanged
// when there is no note.
func withStorageNote(msg, note string) string {
	if note == "" {
		return msg
	}
	return msg + "\n" + note
}

// storageStatus is the status line for a storage response: the numeric code and
// Go's standard text for it. resp.Status carries the reason phrase the storage
// chose, which can quote a signature (cli#3855).
func storageStatus(code int) string {
	if t := http.StatusText(code); t != "" {
		return strconv.Itoa(code) + " " + t
	}
	return strconv.Itoa(code)
}
