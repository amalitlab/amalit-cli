package team

import "testing"

// cli#4311: a qualified task ref reads in every scheme, flat or with the App embedded.
func TestTaskRefPartsReadsEveryScheme4311(t *testing.T) {
	for _, s := range []string{"ama", "hrn", "urn"} {
		for _, ref := range []string{
			s + ":agenttask:acme.com:eng-team:AT1.2",
			s + ":agenttask:" + s + ":app:acme.com:eng-team:AT1.2",
		} {
			root, slug, handle, ok := taskRefParts(ref)
			if !ok || root != "acme.com" || slug != "eng-team" || handle != "AT1.2" {
				t.Errorf("taskRefParts(%q) = %q %q %q %v", ref, root, slug, handle, ok)
			}
		}
	}
}
