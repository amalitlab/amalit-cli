package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The upload refusal puts the 403 hint on the status line and the storage note
// on its own line after it, byte for byte (cli#3884; the download side is
// pinned in internal/cmd/asset).
func TestAssetUploadStorageNoteLayoutIsExact3884(t *testing.T) {
	const expires = "2026-08-06T01:00:00Z"
	for _, c := range []struct {
		name   string
		status int
		want   string
	}{
		{"400", http.StatusBadRequest,
			"upload rejected by storage: 400 Bad Request\n(response body too large to show)"},
		{"403", http.StatusForbidden,
			"upload rejected by storage: 403 Forbidden (the presigned upload expired at " + expires + " — re-run)\n(response body too large to show)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(strings.Repeat("x", 300<<10)))
			}))
			defer store.Close()
			begin := `{"data":{"beginAssetUploadV2":{"uploadId":"up1","putUrl":"` + store.URL +
				`/bucket/key","putHeaders":[],"storageKey":"k","maxSizeBytes":10485760,` +
				`"allowedMimeType":"image/png","expiresAt":"` + expires + `"}}}`
			gql := fakeGraphQL(t, map[string]string{"GetMemory": assetMemoryResp, "BeginAssetUpload": begin})
			f, _ := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs([]string{"asset", "upload", writeTempFile(t, "logo.png", "PNGDATA"), "-m", "acme.com::kb", "--server", gql.URL})
			err := root.Execute()
			if err == nil {
				t.Fatal("a non-2xx from storage must fail the upload")
			}
			if err.Error() != c.want {
				t.Errorf("got %q, want %q", err.Error(), c.want)
			}
		})
	}
}
