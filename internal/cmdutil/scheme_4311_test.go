package cmdutil

import "testing"

// cli#4311: every literal scheme check reads ama:, hrn: and the legacy urn:
// alike. One row per scheme for each check that used to name one spelling.
var schemes4311 = []string{"ama", "hrn", "urn"}

func TestHasURNTypeReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		if !HasURNType(s+":worker:acme.com:team:iris", "worker") {
			t.Errorf("%s:worker: not read as a worker URN", s)
		}
		if !HasURNType("  "+s+":WORKER:acme.com:team:iris", "worker") {
			t.Errorf("%s: case and surrounding space must not matter", s)
		}
		if HasURNType(s+":app:acme.com:team", "worker") {
			t.Errorf("%s:app: read as a worker URN", s)
		}
	}
	if HasURNType("acme.com:team:iris", "worker") || HasURNType("", "worker") {
		t.Error("a bare ref is not a typed URN")
	}
}

func TestCanonicalAppRefReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		got, err := CanonicalAppRef("--app", s+":app:acme.com:dev-app")
		if err != nil || got != "ama:app:acme.com:dev-app" {
			t.Errorf("%s:app: = %q, %v; want ama:app:acme.com:dev-app", s, got, err)
		}
		if _, err := CanonicalAppRef("--app", s+":worker:acme.com:t:iris"); err == nil {
			t.Errorf("%s:worker: accepted as an App", s)
		}
	}
}

func TestCanonicalMemoryRefReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		for _, ref := range []string{s + ":mem:acme.com:kb", s + ":memory:acme.com::kb"} {
			if got := CanonicalMemoryRef(ref); got != "ama:mem:acme.com:kb" {
				t.Errorf("CanonicalMemoryRef(%q) = %q", ref, got)
			}
		}
	}
}

func TestInstallRefReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		for _, kind := range []string{"app", "agent"} {
			if _, err := InstallRef(s+":"+kind+":acme.com:thing", kind); err != nil {
				t.Errorf("%s:%s: refused: %v", s, kind, err)
			}
		}
	}
}

func TestEventCodeRefReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		if !IsEventCodeRef(s + ":eventcode:acme.com:agent:build.failed") {
			t.Errorf("%s:eventcode: not read as an event code", s)
		}
	}
}

func TestUserTokenReadsEveryScheme4311(t *testing.T) {
	for _, s := range schemes4311 {
		token, qualified, err := normalizeUserToken(s + ":user:holger")
		if err != nil || !qualified || token != "holger" {
			t.Errorf("%s:user:holger = %q qualified=%v err=%v", s, token, qualified, err)
		}
		if err := RefuseEmailUserRef(s + ":user:holger@example.com"); err != nil {
			t.Errorf("a %s: URN carrying an @ was read as an email: %v", s, err)
		}
	}
}

func TestRefuseEmailUserRefStillRefusesEmails4311(t *testing.T) {
	// A scheme prefix exempts a URN from the email refusal; an address that
	// merely starts with a scheme word, or carries no scheme, is still refused.
	for _, v := range []string{"ada@acme.com", "ama@acme.com", "hrn@acme.com", "urn@acme.com", "@ada", " Ada.Secret@acme.com ", "ama.user:x@acme.com"} {
		if err := RefuseEmailUserRef(v); err == nil {
			t.Errorf("%q was not refused as an email", v)
		}
	}
}

// An address is refused unless it starts with a URN scheme the library knows
// (urnlib.HasSchemePrefix, the server's own rule): foo: is not one, so
// "foo:alice@example.com" is an email and is refused; ama: is one, so
// "ama:alice@example.com" passes this client-side check and the server judges
// it as a URN, which it is not. Intended: the CLI does not second-guess the
// scheme word, it only keeps a bare email off the wire.
func TestRefuseEmailUserRefSchemeWordRows4335(t *testing.T) {
	for v, refused := range map[string]bool{
		"foo:alice@example.com": true,
		"ama:alice@example.com": false,
	} {
		if err := RefuseEmailUserRef(v); (err != nil) != refused {
			t.Errorf("%q: refused=%v, want %v (err=%v)", v, err != nil, refused, err)
		}
	}
}

func TestNodeHeaderLineReadsEveryScheme4311(t *testing.T) {
	if GetHeaderPrefix("Title\nurn:node:acme.com:kb:loc\n\nbody") {
		t.Error("a urn:node: line was read as a get header; node get never printed that spelling")
	}
	for _, s := range schemes4311[:2] { // urn: was never a header spelling
		body := "Title\n" + s + ":node:acme.com:kb:loc\n\nbody"
		if !GetHeaderPrefix(body) {
			t.Errorf("a %s:node: header line is not read as a get header", s)
		}
	}
}
