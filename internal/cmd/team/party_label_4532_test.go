package team

import "testing"

func ptr4532(s string) *string { return &s }

// cli#4532 line 1: a Worker may have no name (amalit-server#8876), and the platform then shows its URN. A party read
// the same way: the name, else the URN, else the id; never a blank.
func TestAPartyShowsNameThenURNThenID4532(t *testing.T) {
	const urn = "hrn:worker:acme.com:eng-team:wkr1"
	for name, c := range map[string]struct {
		p    taskPartyDTO
		want string
	}{
		"named":             {taskPartyDTO{ID: "w1", Kind: "WORKER", Name: ptr4532("Iris"), Urn: ptr4532(urn)}, "Iris"},
		"nameless worker":   {taskPartyDTO{ID: "w1", Kind: "WORKER", Urn: ptr4532(urn)}, urn},
		"empty name":        {taskPartyDTO{ID: "w1", Kind: "WORKER", Name: ptr4532(""), Urn: ptr4532(urn)}, urn},
		"nothing but an id": {taskPartyDTO{ID: "w1", Kind: "WORKER"}, "w1"},
		"a person":          {taskPartyDTO{ID: "u1", Kind: "USER", Name: ptr4532("holger")}, "holger"},
	} {
		if got := partyCell(&c.p); got != c.want {
			t.Errorf("%s: partyCell = %q, want %q", name, got, c.want)
		}
		if got := partyLabel(c.p); got != c.want {
			t.Errorf("%s: partyLabel = %q, want %q", name, got, c.want)
		}
	}
}

// W8: the prefix a Worker's notes live under, read from the address of its state note.
func TestWorkerNotePrefix4532(t *testing.T) {
	for name, c := range map[string]struct {
		urn    *string
		prefix string
		ok     bool
	}{
		"own memory":          {ptr4532("ama:node:acme.com:iris-work:state"), "", true},
		"own memory, grammar": {ptr4532("hrn:node:acme.com:iris-work:state"), "", true},
		"shared memory":       {ptr4532("hrn:node:acme.com:eng-team-shared:workers:w1:state"), "workers:w1:", true},
		"not served":          {nil, "", false},
		"empty":               {ptr4532(""), "", false},
		"another loc":         {ptr4532("hrn:node:acme.com:m:notes:state"), "", false},
		"a path up":           {ptr4532("hrn:node:acme.com:m:workers:../x:state"), "", false},
		"deeper":              {ptr4532("hrn:node:acme.com:m:workers:w1:x:state"), "", false},
		"no state leaf":       {ptr4532("hrn:node:acme.com:m:workers:w1:other"), "", false},
	} {
		got, err := workerNotePrefix(c.urn)
		if (err == nil) != c.ok || got != c.prefix {
			t.Errorf("%s: prefix %q err %v, want %q ok=%v", name, got, err, c.prefix, c.ok)
		}
	}
}
