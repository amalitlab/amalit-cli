package cmd

// hadron-cli#3823: host join and leave named the server whole (human lines
// and the --json "server" field), so a `--server http://TOKEN@host` URL put
// its userinfo on the screen and into the JSON an agent parses.

import (
	"strings"
	"testing"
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
	if r.err == nil {
		t.Fatal("a second join was accepted")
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
