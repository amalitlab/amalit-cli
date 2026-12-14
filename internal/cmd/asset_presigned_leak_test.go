package cmd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// A presigned URL is a live credential until it expires, and net/http prints it
// whole inside a transport error (`Get "<url>": …`). These pins use synthetic
// URLs only (cli#3838).
const leakSecret = "SYNTHETICSIG0123"

// closedPortURL is a synthetic presigned URL on a server that drops every
// connection, with a secret in the query, a fragment and userinfo. A server
// that hangs up is deterministic where a closed port can be taken by another
// process between the close and the dial.
func closedPortURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	return "http://user:" + leakSecret + "pw@" + addr + "/bucket/key?X-Amz-Signature=" + leakSecret + "#frag" + leakSecret
}

func assertNoLeak(t *testing.T, msg, want string) {
	t.Helper()
	if strings.Contains(msg, leakSecret) || strings.Contains(msg, "X-Amz-Signature") {
		t.Errorf("the error prints part of the presigned URL: %q", msg)
	}
	if !strings.Contains(msg, want) {
		t.Errorf("the error should still say %q; got %q", want, msg)
	}
}

func TestAssetGetTransportErrorPrintsNoPresignedURL(t *testing.T) {
	dl := `{"data":{"assetDownloadUrl":{"url":"` + closedPortURL(t) + `","filename":"one.png","mimeType":"image/png","sizeBytes":7,"expiresAt":"2026-08-06T00:05:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "get", "a1", "-o", filepath.Join(t.TempDir(), "out.png"), "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a refused connection must fail the download")
	}
	assertNoLeak(t, err.Error(), "download:")
}

func TestAssetGetBadURLPrintsNoPresignedURL(t *testing.T) {
	bad := "http://host:badport/key?X-Amz-Signature=" + leakSecret
	dl := `{"data":{"assetDownloadUrl":{"url":"` + bad + `","filename":"one.png","mimeType":"image/png","sizeBytes":7,"expiresAt":"2026-08-06T00:05:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"AssetDownloadUrl": dl})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "get", "a1", "-o", filepath.Join(t.TempDir(), "out.png"), "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("an unparseable URL must fail the download")
	}
	assertNoLeak(t, err.Error(), "build download request:")
}

func TestAssetUploadTransportErrorPrintsNoPresignedURL(t *testing.T) {
	put := closedPortURL(t)
	begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + put +
		`","putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
		`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
	src := writeTempFile(t, "logo.png", "PNGDATA")
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "upload", src, "-m", "acme.com::kb", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("a refused connection must fail the upload")
	}
	assertNoLeak(t, err.Error(), "upload:")
}

func TestAssetUploadBadURLPrintsNoPresignedURL(t *testing.T) {
	bad := "http://host:badport/key?X-Amz-Signature=" + leakSecret
	begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + bad +
		`","putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
		`"allowedMimeType":"image/png","expiresAt":"2026-08-06T01:00:00Z"}}}`
	gql := fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
	src := writeTempFile(t, "logo.png", "PNGDATA")
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"asset", "upload", src, "-m", "acme.com::kb", "--server", gql.URL})
	err := root.Execute()
	if err == nil {
		t.Fatal("an unparseable URL must fail the upload")
	}
	assertNoLeak(t, err.Error(), "build upload request:")
}
