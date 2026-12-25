package cmdutil

import (
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

type kvStore4481 map[string]string

func (kvStore4481) Name() string { return "kv" }
func (s kvStore4481) Get(k string) (string, error) {
	if v, ok := s[k]; ok && v != "" {
		return v, nil
	}
	return "", store.ErrNotFound
}
func (s kvStore4481) Set(k, v string) error { s[k] = v; return nil }
func (s kvStore4481) Delete(k string) error { delete(s, k); return nil }

func liveImp4481(t *testing.T) string {
	t.Helper()
	p, err := json.Marshal(map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "imp": map[string]string{"sid": "s1"}})
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"HS256"}`)) + "." + enc(p) + "." + enc([]byte("sig"))
}

// cli#4481 (the gate's security question): with an https impersonation stored, under
// its new key and under the old scheme-less key, a command against http://x on the
// same host gets exactly the credential a plain sign-in would give it: the admin's
// own http token when there is one, and nothing otherwise. The impersonation never
// selects a different stored credential for the http host.
func TestHTTPCommandIgnoresAnHTTPSImpersonation4481(t *testing.T) {
	t.Setenv(store.EnvToken, "")
	imp := liveImp4481(t)
	token := func(seed kvStore4481) (string, auth.TokenSource) {
		t.Helper()
		f := NewFactory()
		f.ServerFlag = "http://x.example"
		f.TokenStoreFn = func() store.Store { return seed }
		tok, src, err := f.Token()
		if err != nil {
			t.Fatal(err)
		}
		return tok, src
	}
	httpsImp := kvStore4481{"https://x.example#impersonation": imp, "x.example#impersonation": imp}
	for name, extra := range map[string]kvStore4481{
		"an http sign-in":       {"http://x.example": "admin-http"},
		"no http sign-in":       {},
		"an https sign-in only": {"https://x.example": "admin-https", "x.example": "admin-old"},
	} {
		plain := kvStore4481{}
		with := kvStore4481{}
		for k, v := range extra {
			plain[k], with[k] = v, v
		}
		for k, v := range httpsImp {
			with[k] = v
		}
		wantTok, wantSrc := token(plain)
		gotTok, gotSrc := token(with)
		if gotTok != wantTok || gotSrc != wantSrc {
			t.Errorf("%s: with an https impersonation stored, http got (%q, %v); a plain sign-in gives (%q, %v)", name, gotTok, gotSrc, wantTok, wantSrc)
		}
	}
}
