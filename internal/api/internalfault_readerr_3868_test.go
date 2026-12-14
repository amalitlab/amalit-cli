package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// errSecretRead3868 stands for an underlying read error whose text must never
// reach the output (a transport error can quote a URL).
var errSecretRead3868 = errors.New("read tcp: SECRET-UNDERLYING-TEXT")

// faultThenErr3868 returns a complete fault envelope and then a non-EOF error.
type faultThenErr3868 struct{ done bool }

func (r *faultThenErr3868) Read(p []byte) (int, error) {
	if r.done {
		return 0, errSecretRead3868
	}
	r.done = true
	return copy(p, `{"code":"INTERNAL_SERVER_ERROR","requestId":"4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"}`), errSecretRead3868
}

func TestReadPlainHTTPFaultReadErrorIsFixedDiagnostic3868(t *testing.T) {
	entries := map[string]func(r *faultThenErr3868) ([]byte, error){
		"ReadPlainHTTPFault": func(r *faultThenErr3868) ([]byte, error) {
			return ReadPlainHTTPFault(http.Header{}, r, 0)
		},
		"ReadPlainHTTPFaultWith": func(r *faultThenErr3868) ([]byte, error) {
			return ReadPlainHTTPFaultWith(http.Header{}, r, 0, CanonicalRequestUUID)
		},
	}
	for name, call := range entries {
		t.Run(name, func(t *testing.T) {
			body, err := call(&faultThenErr3868{})
			if err == nil {
				t.Fatalf("a body read that fails must be an error, got body %q", body)
			}
			if !errors.Is(err, ErrPlainFaultBodyUnreadable) {
				t.Errorf("want ErrPlainFaultBodyUnreadable, got %v", err)
			}
			if _, isFault := InternalFaultOf(err); isFault {
				t.Error("partial bytes before a read error must not be classified as a fault")
			}
			if strings.Contains(err.Error(), "SECRET-UNDERLYING-TEXT") {
				t.Errorf("underlying error text leaked: %q", err.Error())
			}
			if body != nil {
				t.Errorf("no bytes may be returned with a read error, got %q", body)
			}
		})
	}
}
