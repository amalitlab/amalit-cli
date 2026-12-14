package team

import "testing"

// Only literal trailing slashes of the PATH are trimmed. A slash at the end of a query or fragment
// is part of that value, and an encoded one (%2F) is part of the path, so either keeps two servers
// apart (cli#3793 BLIND delta P2 and LOCAL F4 at d8c9e877; LOCAL F2). A literal path slash before a
// query or fragment is still the same server.
func TestNormalizedServerTrimsOnlyThePath3785(t *testing.T) {
	same := [][2]string{
		{"https://h/p/", "https://h/p"},
		{"https://h/p//", "https://h/p"},
		{"HTTPS://H.Example/p", "https://h.example/p"},
		{"https://h/p/?x=1", "https://h/p?x=1"},
		{"https://h/p/#f", "https://h/p#f"},
		{"https://h/", "https://h"},
		{" https://h/p/ ", "https://h/p"},
	}
	for _, c := range same {
		if a, b := normalizedServer(c[0]), normalizedServer(c[1]); a != b {
			t.Errorf("%q and %q name the same server, normalized %q vs %q", c[0], c[1], a, b)
		}
	}
	apart := [][2]string{
		{"https://h/p?x=/", "https://h/p?x="},
		{"https://h/Prod?tenant=A/", "https://h/Prod?tenant=A"},
		{"https://h/p#/", "https://h/p"},
		{"https://h/p#f/", "https://h/p#f"},
		{"https://h/p%2F", "https://h/p"},
		{"https://h/Prod", "https://h/prod"},
	}
	for _, c := range apart {
		if a, b := normalizedServer(c[0]), normalizedServer(c[1]); a == b {
			t.Errorf("%q and %q are different servers, both normalized to %q", c[0], c[1], a)
		}
	}
}
