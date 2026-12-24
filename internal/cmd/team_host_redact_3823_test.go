package cmd

// hadron-cli#3823: host join and leave named the server whole (human lines
// and the --json "server" field), so a `--server http://TOKEN@host` URL put
// its userinfo on the screen and into the JSON an agent parses.

import (
	authpkg "github.com/amalitlab/amalit-cli/v2/internal/auth"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/auth/store"
)

const secretUser3823 = "TOKEN3823secret"

// userinfoSrv3823 is s reached through a URL that carries userinfo.
func userinfoSrv3823(s *srv3239) *srv3239 {
	return &srv3239{t: s.t, url: strings.Replace(s.url, "http://", "http://"+secretUser3823+"@", 1)}
}

func (r run3239) assertNoSecret3823(t *testing.T) {
	t.Helper()
	for name, text := range map[string]string{"stdout": r.out, "stderr": r.errOut} {
		if strings.Contains(text, secretUser3823) {
			t.Errorf("%s carries the URL's userinfo:\n%s", name, text)
		}
	}
	if r.err != nil && strings.Contains(r.err.Error(), secretUser3823) {
		t.Errorf("the error carries the URL's userinfo: %v", r.err)
	}
}

func TestHostJoin3823SuccessLineAndJSONDropUserinfo(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		s := newSrv3239(t, nil)
		args := []string{"team", "host", "join", "--app", "acme.com:eng", "--label", "Box"}
		if asJSON {
			args = append(args, "--json")
		}
		r := exec3239(t, userinfoSrv3823(s), nil, args...)
		if r.err != nil {
			t.Fatalf("join: %v\n%s", r.err, r.errOut)
		}
		r.assertNoSecret3823(t)
		if !strings.Contains(r.out, "127.0.0.1") {
			t.Errorf("the output no longer names the host:\n%s", r.out)
		}
	}
}

func TestHostJoin3823AlreadyHeldRefusalDropsUserinfo(t *testing.T) {
	s := userinfoSrv3823(newSrv3239(t, nil))
	r := exec3239(t, s, func(dir string) {
		writeStore3239(t, dir, 0o600, [4]string{s.url, app3239, "box1", key3239})
	}, "team", "host", "join", "--app", "acme.com:eng")
	if r.err == nil || !strings.Contains(r.err.Error(), "already holds") {
		t.Fatalf("want the already-holds refusal, got %v", r.err)
	}
	r.assertNoSecret3823(t)
}

func TestHostLeave3823MessagesAndJSONDropUserinfo(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		s := userinfoSrv3823(newSrv3239(t, nil))
		args := []string{"team", "host", "leave", "--app", "acme.com:eng", "--yes"}
		if asJSON {
			args = append(args, "--json")
		}
		r := exec3239(t, s, func(dir string) {
			writeStore3239(t, dir, 0o600, [4]string{s.url, app3239, "box1", key3239})
		}, args...)
		if r.err != nil {
			t.Fatalf("leave: %v\n%s", r.err, r.errOut)
		}
		r.assertNoSecret3823(t)
	}
}

// QA F1/F2 and BLIND at cb7bef4b: auth login (text and JSON) and auth logout
// (JSON, both outcomes) printed the server whole.
func TestAuthLogout3823JSONDropsUserinfoQueryAndFragment(t *testing.T) {
	for _, raw := range []string{
		"http://" + secretUser3823 + "@127.0.0.1:9",
		"http://127.0.0.1:9/?key=" + secretUser3823,
		"http://127.0.0.1:9/#" + secretUser3823,
	} {
		for _, asJSON := range []bool{false, true} {
			f, out := testFactory(t)
			args := []string{"auth", "logout", "--server", raw}
			if asJSON {
				args = append(args, "--json")
			}
			root := NewRootCmd(f)
			root.SetArgs(args)
			if err := root.Execute(); err != nil {
				t.Fatalf("logout %s: %v", raw, err)
			}
			if strings.Contains(out.String(), secretUser3823) {
				t.Errorf("logout %s carries the secret:\n%s", raw, out.String())
			}
		}
	}
}

func TestAuthLoginWithToken3823DropsUserinfoQueryAndFragment(t *testing.T) {
	gql := fakeGraphQL(t, map[string]string{})
	for _, suffix := range []string{"", "/?key=" + secretUser3823, "/#" + secretUser3823} {
		for _, asJSON := range []bool{false, true} {
			f, out := testFactory(t)
			f.IOStreams.In = strings.NewReader("hdr_user_login3823\n")
			raw := strings.Replace(gql.URL, "http://", "http://"+secretUser3823+"@", 1) + suffix
			args := []string{"auth", "login", "--with-token", "--no-install-skills", "--server", raw}
			if asJSON {
				args = append(args, "--json")
			}
			root := NewRootCmd(f)
			root.SetArgs(args)
			_ = root.Execute()
			errText := f.IOStreams.ErrOut.(*strings.Builder).String()
			for name, text := range map[string]string{"stdout": out.String(), "stderr": errText} {
				if strings.Contains(text, secretUser3823) {
					t.Errorf("login %s (%s) carries the secret:\n%s", raw, name, text)
				}
			}
			if !strings.Contains(out.String(), "127.0.0.1") {
				t.Errorf("login %s printed no server:\n%s\n%s", raw, out.String(), errText)
			}
		}
	}
}

func TestServerInfo3823BaseURLDropsUserinfo(t *testing.T) {
	gql, _ := captureGraphQL(t, map[string]string{"ServerInfo": `{"data":{"serverInfo":{"version":"0.10.0","baseUrl":"https://` + secretUser3823 + `@srv.example/?k=` + secretUser3823 + `"}}}`})
	for _, asJSON := range []bool{false, true} {
		f, out := testFactory(t)
		args := []string{"server-info", "--server", gql.URL}
		if asJSON {
			args = append(args, "--json")
		}
		root := NewRootCmd(f)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if strings.Contains(out.String(), secretUser3823) {
			t.Errorf("server-info carries the baseUrl's secret:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "srv.example") {
			t.Errorf("server-info lost the base url host:\n%s", out.String())
		}
	}
}

// Peter's ruling 7696112992, items 2 and 5.
func TestAuthPasskeyCommandsPrintNoServerSecret3823(t *testing.T) {
	for _, sub := range [][]string{{"auth", "passkey", "list"}, {"auth", "passkey", "revoke-page"}} {
		f, out := testFactory(t)
		errOut := &strings.Builder{}
		f.IOStreams.ErrOut = errOut
		root := NewRootCmd(f)
		root.SetArgs(append(sub, "--server", "http://"+secretUser3823+"@127.0.0.1:1/?k="+secretUser3823))
		err := root.Execute()
		all := out.String() + errOut.String()
		if err != nil {
			all += err.Error()
		}
		if err == nil || strings.Contains(all, secretUser3823) {
			t.Errorf("%v: want a refusal that names no secret, got err=%v\n%s", sub, err, all)
		}
	}
}

func TestAuthLogoutWithAStoredCredentialDropsUserinfo3823(t *testing.T) {
	f, out := testFactory(t)
	host := "127.0.0.1:9"
	// logout purges the real backends, so the credential goes into the file
	// backend under the test's isolated config home.
	if err := (store.File{}).Set(authpkg.TokenKey("http://"+host), "hdr_user_stored3823"); err != nil {
		t.Fatal(err)
	}
	root := NewRootCmd(f)
	root.SetArgs([]string{"auth", "logout", "--json", "--server", "http://" + secretUser3823 + "@" + host + "/?k=" + secretUser3823})
	if err := root.Execute(); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if strings.Contains(out.String(), secretUser3823) || !strings.Contains(out.String(), "logged_out") {
		t.Errorf("want logged_out without the secret:\n%s", out.String())
	}
}

// cli#3851 item 3: the same pins for a query and a fragment on the server URL.
const secretTail3851 = "TAIL3851secret"

func tailSrv3851(s *srv3239, tail string) *srv3239 {
	return &srv3239{t: s.t, url: s.url + tail}
}

func (r run3239) assertNoTail3851(t *testing.T) {
	t.Helper()
	for name, text := range map[string]string{"stdout": r.out, "stderr": r.errOut} {
		if strings.Contains(text, secretTail3851) {
			t.Errorf("%s carries the URL's query or fragment:\n%s", name, text)
		}
	}
	if r.err != nil && strings.Contains(r.err.Error(), secretTail3851) {
		t.Errorf("the error carries the URL's query or fragment: %v", r.err)
	}
}

func TestHostJoinLeave3851QueryAndFragmentAreDropped(t *testing.T) {
	for _, tail := range []string{"/?sig=" + secretTail3851, "/#" + secretTail3851} {
		// The already-held refusal needs no network, so it runs for both. The
		// conflict message must be the one reached, or the pin proves nothing.
		s := tailSrv3851(newSrv3239(t, nil), tail)
		r := exec3239(t, s, func(dir string) {
			writeStore3239(t, dir, 0o600, [4]string{s.url, app3239, "box1", key3239})
		}, "team", "host", "join", "--app", "acme.com:eng")
		if r.err == nil || !strings.Contains(r.err.Error(), "already holds") {
			t.Fatalf("tail %q: want the already-holds refusal, got %v", tail, r.err)
		}
		r.assertNoTail3851(t)
	}
	// The full join and leave run for both, in text and JSON: net/http drops a
	// fragment from the request, so the success output is the part to check.
	for _, c := range []struct {
		tail   string
		asJSON bool
	}{{"/?sig=" + secretTail3851, false}, {"/?sig=" + secretTail3851, true}, {"/#" + secretTail3851, false}, {"/#" + secretTail3851, true}} {
		tail, asJSON := c.tail, c.asJSON
		s := tailSrv3851(newSrv3239(t, nil), tail)
		args := []string{"team", "host", "join", "--app", "acme.com:eng", "--label", "Box"}
		if asJSON {
			args = append(args, "--json")
		}
		r := exec3239(t, s, nil, args...)
		if r.err != nil {
			t.Fatalf("join: %v\n%s", r.err, r.errOut)
		}
		r.assertNoTail3851(t)

		leave := []string{"team", "host", "leave", "--app", "acme.com:eng", "--yes"}
		if asJSON {
			leave = append(leave, "--json")
		}
		r = exec3239(t, s, func(dir string) {
			writeStore3239(t, dir, 0o600, [4]string{s.url, app3239, "box1", key3239})
		}, leave...)
		if r.err != nil {
			t.Fatalf("leave: %v\n%s", r.err, r.errOut)
		}
		r.assertNoTail3851(t)
	}
}
