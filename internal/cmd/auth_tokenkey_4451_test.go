package cmd

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth"
	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

// cli#4451: login writes only the scheme-aware key, never the old host-only one.
func TestAuthLoginWritesSchemeAwareKey4451(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{})
	f, _ := testFactory(t)
	shared := memStore{}
	f.TokenStoreFn = func() store.Store { return shared }
	f.IOStreams.In = strings.NewReader("hdr_user_login4451\n")
	root := NewRootCmd(f)
	root.SetArgs([]string{"auth", "login", "--with-token", "--no-install-skills", "--server", gql.URL})
	if err := root.Execute(); err != nil {
		t.Fatalf("login: %v", err)
	}
	if got := shared[auth.TokenKey(gql.URL)]; got != "hdr_user_login4451" {
		t.Errorf("token not stored under TokenKey %q: %v", auth.TokenKey(gql.URL), shared)
	}
	if _, ok := shared[auth.Host(gql.URL)]; ok {
		t.Errorf("login wrote the old host-only key: %v", shared)
	}
}

// cli#4451: logout of an https server purges the new key and the old one, so the
// fallback cannot sign the user in again; logout of an http server never touches
// the old key (it is an https sign-in's).
func TestAuthLogoutPurgesBothKeys4451(t *testing.T) {
	logout := func(t *testing.T, server string, seed map[string]string) {
		t.Helper()
		f, _ := testFactory(t)
		for k, v := range seed {
			if err := (store.File{}).Set(k, v); err != nil {
				t.Fatal(err)
			}
		}
		root := NewRootCmd(f)
		root.SetArgs([]string{"auth", "logout", "--server", server})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	held := func(k string) bool { _, err := (store.File{}).Get(k); return err == nil }

	logout(t, "https://x4451.example:443", map[string]string{"x4451.example:443": "old", auth.TokenKey("https://x4451.example"): "new"})
	if held("x4451.example:443") || held(auth.TokenKey("https://x4451.example")) {
		t.Error("https logout left a key behind: the fallback would sign the user in again")
	}

	logout(t, "http://y4451.example", map[string]string{"y4451.example": "old", auth.TokenKey("http://y4451.example"): "new"})
	if held(auth.TokenKey("http://y4451.example")) {
		t.Error("http logout left the new key behind")
	}
	if !held("y4451.example") {
		t.Error("http logout removed the old key, which belongs to an https sign-in")
	}
}

// cli#4451: a "not signed in" on an http server says so when an earlier, scheme-less sign-in is still stored.
func TestNotSignedInHintsAtASchemelessSignIn4451(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{})
	run := func(seed map[string]string) string {
		t.Helper()
		f, _ := testFactory(t)
		t.Setenv("AMALIT_TOKEN", "")
		f.TokenStoreFn = func() store.Store { return memStore(seed) }
		root := NewRootCmd(f)
		root.SetArgs([]string{"memory", "ls", "--server", gql.URL})
		err := root.Execute()
		if err == nil {
			t.Fatal("want a not-signed-in refusal")
		}
		return err.Error()
	}
	if msg := run(map[string]string{auth.Host(gql.URL): "tok-old"}); !strings.Contains(msg, "no scheme and is only used for https") || strings.Contains(msg, "tok-old") {
		t.Errorf("want the hint and never the token, got: %s", msg)
	}
	if msg := run(map[string]string{}); strings.Contains(msg, "no scheme") {
		t.Errorf("no hint when nothing is stored: %s", msg)
	}
}
