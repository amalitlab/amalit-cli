package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4476 (amalit-server#8528): a deleted App secret ends its grants with a
// state of their own, SECRET_DELETED. The CLI prints state as the server sent
// it and derives nothing, so the word needs no code to print; these pins keep
// it that way, and the help that lists the state words and the use-refusal
// codes names it.

// secretDeletedWorker4476 is the worker's own read of a grant that ended
// because its secret was deleted.
func secretDeletedWorker4476() string {
	return strings.Replace(strings.Replace(workerGrant1832, `"state":"ACTIVE"`, `"state":"SECRET_DELETED"`, 1), `"allows":true`, `"allows":false`, 1)
}

// grant get and grant list print the state word as sent, in text and in --json.
func TestGrantSecretDeletedStatePrintsAsSent4476(t *testing.T) {
	item := secretDeletedWorker4476()
	for _, tc := range []struct {
		op, resp string
		argv     []string
	}{
		{"TeamGrants", `{"data":{"grants":{"items":[` + item + `],"total":1}}}`, []string{"team", "grant", "list"}},
		{"TeamGrant", `{"data":{"grant":` + item + `}}`, []string{"team", "grant", "get", "g1"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			_, out, err := runTeamTask(t, map[string]string{tc.op: tc.resp}, tc.argv...)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "SECRET_DELETED") || strings.Contains(out, "ACTIVE") || !strings.Contains(out, "no") {
				t.Errorf("state is printed as sent, with allows no:\n%s", out)
			}
			_, jout, err := runTeamTask(t, map[string]string{tc.op: tc.resp}, append(append([]string{}, tc.argv...), "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				State  string `json:"state"`
				Allows bool   `json:"allows"`
				Items  []struct {
					State string `json:"state"`
				} `json:"items"`
			}
			if e := json.Unmarshal([]byte(jout), &got); e != nil {
				t.Fatal(e, jout)
			}
			state := got.State
			if len(got.Items) == 1 {
				state = got.Items[0].State
			}
			if state != "SECRET_DELETED" || got.Allows {
				t.Errorf("--json state %q allows %v:\n%s", state, got.Allows, jout)
			}
		})
	}
}

// The manager's read prints the state and secretDeletedAt (the fact beside the
// state, like holderDepartedAt), null while the secret stands, in text and --json.
func TestGrantSecretDeletedManagerReadShowsTheStamp4476(t *testing.T) {
	ended := strings.Replace(strings.Replace(managerGrant1846, `"state":"HOLDER_GONE"`, `"state":"SECRET_DELETED","secretDeletedAt":"secret-gone-at"`, 1), `"holderDepartedAt":"gone-at"`, `"holderDepartedAt":null`, 1)
	live := strings.Replace(managerGrant1846, `"state":"HOLDER_GONE"`, `"state":"ACTIVE","secretDeletedAt":null`, 1)
	page := `{"data":{"appGrants":{"total":2,"items":[` + ended + `,` + live + `]}}}`
	_, out, _, err := runManage1846(t, map[string]string{"TeamAppGrants": page}, "team", "grant", "app-list", "acme.com:eng")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SECRET DELETED", "SECRET_DELETED", "secret-gone-at"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	_, jout, _, err := runManage1846(t, map[string]string{"TeamAppGrants": page}, "team", "grant", "app-list", "acme.com:eng", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var dto struct {
		Items []map[string]any `json:"items"`
	}
	if e := json.Unmarshal([]byte(jout), &dto); e != nil {
		t.Fatal(e)
	}
	if len(dto.Items) != 2 || dto.Items[0]["secretDeletedAt"] != "secret-gone-at" || dto.Items[0]["state"] != "SECRET_DELETED" {
		t.Errorf("ended grant: %v", dto.Items)
	}
	if v, present := dto.Items[1]["secretDeletedAt"]; !present || v != nil {
		t.Errorf("a grant whose secret stands carries secretDeletedAt null, not an absent key: %v", dto.Items[1])
	}
}

// Every help page that lists the state words or the use-refusal codes names
// the new one; the signing-request page says a deleted secret makes it STALE.
func TestGrantSecretDeletedIsNamedInHelp4476(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"team", "grant", "get", "--help"}, "SECRET_DELETED"},
		{[]string{"team", "grant", "list", "--help"}, "SECRET_DELETED"},
		{[]string{"team", "grant", "app-list", "--help"}, "SECRET_DELETED"},
		{[]string{"team", "grant", "create", "--help"}, "SECRET_DELETED"},
		{[]string{"team", "grant", "use", "--help"}, "GRANT_SECRET_DELETED"},
		{[]string{"team", "grant", "signing-request", "get", "--help"}, "its secret was deleted"},
	} {
		t.Run(strings.Join(tc.argv[:len(tc.argv)-1], " "), func(t *testing.T) {
			f, out := testFactory(t)
			root := NewRootCmd(f)
			root.SetArgs(tc.argv)
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if help := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(help, tc.want) {
				t.Errorf("help lacks %q:\n%s", tc.want, help)
			}
		})
	}
}
