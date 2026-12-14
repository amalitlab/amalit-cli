package asset

import (
	"io"
	"net/http"

	"github.com/hadron-memory/hadron-cli/internal/api"
)

// storageErrorDetail reads a non-2xx object-storage response and returns the
// internal-fault error when the body is one, otherwise the text that may follow
// the status line.
//
// The body is read only to classify it and is never printed: a storage error
// can quote the presigned signature (in the URL, or alone as
// <SignatureProvided>), and redacting URL forms would miss the bare one
// (cli#3855). The one thing echoed is api.OversizedBodyNote, a fixed string
// standing in for a body too large to read (cli#898).
func storageErrorDetail(h http.Header, r io.Reader) (string, error) {
	body, fault := api.ReadPlainHTTPFault(h, r, 0)
	if fault != nil {
		return "", fault
	}
	if string(body) == api.OversizedBodyNote {
		return "\n" + api.OversizedBodyNote, nil
	}
	return "", nil
}
