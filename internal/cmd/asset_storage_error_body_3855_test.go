package cmd

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hadron-memory/hadron-cli/internal/exitcode"
)

// A storage error body can quote the presigned URL, or the signature on its own
// (an S3 SignatureDoesNotMatch body carries <SignatureProvided> and
// <StringToSign>). asset get/upload withhold that body. Synthetic values only
// (cli#3855).
const storageSig3855 = "SYN+THETIC/SIG=0123"

// storageBodies3855 returns the body a hostile or chatty storage could send
// back for the request URL u: the signature raw, percent-encoded and
// XML-escaped, and on its own outside any URL.
func storageBodies3855(u string) map[string]string {
	raw := u + "?X-Amz-Signature=" + storageSig3855 + "&X-Amz-Expires=300"
	return map[string]string{
		"raw URL":     "AccessDenied for " + raw,
		"encoded URL": "AccessDenied for " + url.QueryEscape(raw),
		"XML-escaped": "<Error><Code>AccessDenied</Code><Message>" + strings.ReplaceAll(raw, "&", "&amp;") + "</Message></Error>",
		"on its own":  "<Error><Code>SignatureDoesNotMatch</Code><SignatureProvided>" + storageSig3855 + "</SignatureProvided></Error>",
	}
}

func assertNoSignature3855(t *testing.T, what, text string) {
	t.Helper()
	for _, form := range []string{storageSig3855, url.QueryEscape(storageSig3855), "X-Amz-Signature", "SignatureProvided"} {
		if strings.Contains(text, form) {
			t.Errorf("%s prints part of the storage error body (%q): %q", what, form, text)
		}
	}
}

func TestAssetGetStorageErrorBodyIsNotPrinted3855(t *testing.T) {
	for _, jsonFlag := range []bool{false, true} {
		for name, mk := range map[string]int{"403": http.StatusForbidden, "400": http.StatusBadRequest} {
			for form := range storageBodies3855("x") {
				t.Run(name+"/"+form+map[bool]string{true: "/json", false: "/text"}[jsonFlag], func(t *testing.T) {
					var storeURL string
					store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.WriteHeader(mk)
						_, _ = w.Write([]byte(storageBodies3855(storeURL + "/bucket/key")[form]))
					}))
					defer store.Close()
					storeURL = store.URL
					dl := `{"data":{"assetDownloadUrl":{"url":"` + store.URL + `/bucket/key?X-Amz-Signature=` + url.QueryEscape(storageSig3855) +
						`","filename":"one.png","mimeType":"image/png","sizeBytes":7,"expiresAt":"2026-08-06T00:05:00Z"}}}`
					gql := fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})
					f, out := testFactory(t)
					root := NewRootCmd(f)
					args := []string{"asset", "get", "a1", "-o", filepath.Join(t.TempDir(), "out.png"), "--server", gql.URL}
					if jsonFlag {
						args = append(args, "--json")
					}
					root.SetArgs(args)
					err := root.Execute()
					if err == nil {
						t.Fatal("a non-200 from storage must fail the download")
					}
					streams := err.Error() + out.String() + f.IOStreams.ErrOut.(*strings.Builder).String()
					assertNoSignature3855(t, "asset get", streams)
					if !strings.Contains(err.Error(), "download failed: "+http.StatusText(mk)) && !strings.Contains(err.Error(), "download failed: "+itoa(mk)) {
						t.Errorf("the status line must stay; got %q", err.Error())
					}
					if mk == http.StatusForbidden && !strings.Contains(err.Error(), "may have expired") {
						t.Errorf("the 403 expiry hint must stay; got %q", err.Error())
					}
				})
			}
		}
	}
}

func TestAssetUploadStorageErrorBodyIsNotPrinted3855(t *testing.T) {
	for _, jsonFlag := range []bool{false, true} {
		for name, mk := range map[string]int{"403": http.StatusForbidden, "400": http.StatusBadRequest} {
			for form := range storageBodies3855("x") {
				t.Run(name+"/"+form+map[bool]string{true: "/json", false: "/text"}[jsonFlag], func(t *testing.T) {
					var storeURL string
					store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.WriteHeader(mk)
						_, _ = w.Write([]byte(storageBodies3855(storeURL + "/bucket/key")[form]))
					}))
					defer store.Close()
					storeURL = store.URL
					put := store.URL + "/bucket/key?X-Amz-Signature=" + url.QueryEscape(storageSig3855)
					begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + put +
						`","putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
						`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
					gql := fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
					src := writeTempFile(t, "logo.png", "PNGDATA")
					f, out := testFactory(t)
					root := NewRootCmd(f)
					args := []string{"asset", "upload", src, "-m", "acme.com::kb", "--server", gql.URL}
					if jsonFlag {
						args = append(args, "--json")
					}
					root.SetArgs(args)
					err := root.Execute()
					if err == nil {
						t.Fatal("a non-2xx from storage must fail the upload")
					}
					streams := err.Error() + out.String() + f.IOStreams.ErrOut.(*strings.Builder).String()
					assertNoSignature3855(t, "asset upload", streams)
					if !strings.Contains(err.Error(), "upload rejected by storage: ") {
						t.Errorf("the status line must stay; got %q", err.Error())
					}
					if mk == http.StatusForbidden && !strings.Contains(err.Error(), "expired at") {
						t.Errorf("the 403 expiry hint must stay; got %q", err.Error())
					}
				})
			}
		}
	}
}

// The INTERNAL_SERVER_ERROR envelope is Hadron's, but on a storage response its
// request id is the storage's to choose: it prints only as a canonical UUID
// (Hadron's are), so a signature-shaped value never reaches the output. The
// reason phrase is the storage's too: only the code and Go's standard text print.
const storageHexSig3855 = "0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"

// storageBodyMarker3884 appears only in a storage response body, so finding it
// in the output means the body was printed.
const storageBodyMarker3884 = "SYN-BODY-ONLY-3884"

func storageFault3855(t *testing.T, mode string, hits *atomic.Int32) (*httptest.Server, string) {
	t.Helper()
	body := `{"code":"INTERNAL_SERVER_ERROR","message":"` + storageBodyMarker3884 + `"}`
	switch mode {
	case "body requestId":
		body = `{"code":"INTERNAL_SERVER_ERROR","message":"` + storageBodyMarker3884 + `","requestId":"` + storageHexSig3855 + `"}`
	case "body request_id":
		body = `{"error":"server_error","error_description":"` + storageBodyMarker3884 + `","request_id":"` + storageHexSig3855 + `"}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch mode {
		case "header":
			w.Header().Set("X-Request-Id", storageHexSig3855)
		case "reason phrase":
			// A custom reason phrase needs the raw connection.
			c, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = c.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 403 " + storageHexSig3855 + "\r\nContent-Length: " + itoa(len(storageBodyMarker3884)) +
				"\r\nConnection: close\r\n\r\n" + storageBodyMarker3884)
			_ = rw.Flush()
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, storageHexSig3855
}

func TestAssetStorageFaultAndReasonPhraseCarryNoSignature3855(t *testing.T) {
	for _, mode := range []string{"body requestId", "body request_id", "header", "reason phrase"} {
		for _, jsonFlag := range []bool{false, true} {
			for _, cmdName := range []string{"get", "upload"} {
				t.Run(mode+"/"+cmdName+map[bool]string{true: "/json", false: "/text"}[jsonFlag], func(t *testing.T) {
					var hits atomic.Int32
					store, sig := storageFault3855(t, mode, &hits)
					put := store.URL + "/bucket/key?X-Amz-Signature=" + sig
					var gql *httptest.Server
					var args []string
					if cmdName == "get" {
						dl := `{"data":{"assetDownloadUrl":{"url":"` + put + `","filename":"one.png","mimeType":"image/png","sizeBytes":7,"expiresAt":"2026-08-06T00:05:00Z"}}}`
						gql = fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})
						args = []string{"asset", "get", "a1", "-o", filepath.Join(t.TempDir(), "out.png"), "--server", gql.URL}
					} else {
						begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + put +
							`","putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
							`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
						gql = fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
						args = []string{"asset", "upload", writeTempFile(t, "logo.png", "PNGDATA"), "-m", "acme.com::kb", "--server", gql.URL}
					}
					if jsonFlag {
						args = append(args, "--json")
					}
					f, out := testFactory(t)
					root := NewRootCmd(f)
					root.SetArgs(args)
					err := root.Execute()
					if err == nil {
						t.Fatal("a non-2xx from storage must fail")
					}
					// A failure before the storage request would pass the checks
					// below without exercising them (cli#3870).
					if hits.Load() == 0 {
						t.Fatalf("storage was never reached; the failure came from elsewhere: %v", err)
					}
					// And the error must be the one made from storage's
					// response, not a later or unrelated one (cli#3884).
					want := "the server hit an internal error; no request id was returned"
					if mode == "reason phrase" {
						want = "download failed: 403 Forbidden (the presigned link may have expired"
						if cmdName == "upload" {
							want = "upload rejected by storage: 403 Forbidden (the presigned upload expired at 2026-08-06T01:00:00Z"
						}
					}
					if !strings.Contains(err.Error(), want) {
						t.Errorf("got %q, want it to contain %q", err.Error(), want)
					}
					streams := err.Error() + out.String() + f.IOStreams.ErrOut.(*strings.Builder).String()
					if strings.Contains(streams, sig) {
						t.Errorf("a storage-supplied value reaches the output: %q", streams)
					}
					if strings.Contains(streams, storageBodyMarker3884) {
						t.Errorf("the storage body reaches the output: %q", streams)
					}
				})
			}
		}
	}
}

// A storage error body that cannot be read to the end is neither classified
// from the bytes that did arrive nor allowed to print the read error; the
// status line stays (cli#3868).
func TestAssetGetStorageUnreadableErrorBody3868(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"INTERNAL_SERVER_ERROR","requestId":"4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"}`))
	}))
	defer store.Close()
	dl := `{"data":{"assetDownloadUrl":{"url":"` + store.URL + `/bucket/key","filename":"one.png","mimeType":"image/png","sizeBytes":7,"expiresAt":"2026-08-06T00:05:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "get", "a1", "-o", filepath.Join(t.TempDir(), "out.png"), "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a non-200 from storage must fail the download")
	}
	if exitCodeFor(err) != exitcode.Error {
		t.Errorf("want exit code Error, got %d", exitCodeFor(err))
	}
	msg := err.Error()
	if !strings.Contains(msg, "download failed: 403") || !strings.Contains(msg, "could not be read") {
		t.Errorf("want the status line plus the unreadable note, got %q", msg)
	}
	if !strings.Contains(msg, "may have expired") {
		t.Errorf("the 403 expiry hint must survive an unreadable body, got %q", msg)
	}
	if strings.Contains(msg, "4f0e1c2a") || strings.Contains(msg, "unexpected EOF") || strings.Contains(msg, "internal error") {
		t.Errorf("a partial body or the read error leaked: %q", msg)
	}
}

// The same for upload: an unreadable storage error body keeps the status line
// and the 403 expiry hint, is never classified, and the exit code stays Error
// (cli#3882).
func TestAssetUploadStorageUnreadableErrorBody3882(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"INTERNAL_SERVER_ERROR","requestId":"4f0e1c2a-8b3d-4a6e-9c1f-2d3e4f5a6b7c"}`))
	}))
	defer store.Close()
	begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + store.URL + `/bucket/key",` +
		`"putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
		`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "upload", writeTempFile(t, "logo.png", "PNGDATA"), "-m", "acme.com::kb", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a non-2xx from storage must fail the upload")
	}
	if exitCodeFor(err) != exitcode.Error {
		t.Errorf("want exit code Error, got %d", exitCodeFor(err))
	}
	msg := err.Error()
	if !strings.Contains(msg, "upload rejected by storage: 403") || !strings.Contains(msg, "could not be read") || !strings.Contains(msg, "expired at") {
		t.Errorf("want the status line, the expiry hint and the unreadable note, got %q", msg)
	}
	if strings.Contains(msg, "4f0e1c2a") || strings.Contains(msg, "unexpected EOF") || strings.Contains(msg, "internal error") {
		t.Errorf("a partial body or the read error leaked: %q", msg)
	}
}
