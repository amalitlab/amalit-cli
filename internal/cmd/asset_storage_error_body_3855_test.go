package cmd

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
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
