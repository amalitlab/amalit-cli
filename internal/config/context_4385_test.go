package config

import "testing"

// cli#4385 (pins and small fixes from the #4382 review).

// hostOf: a saved or given server that is not a full URL, or that differs in case, names the same host.
func TestHostRuleNormalisesTheServerHost4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContext("team", "memory", "hrn:mem:team:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("team", "server", "https://api.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	for _, given := range []string{"https://API.example.com", "API.example.com", "api.example.com/", "https://api.example.com:443/path"} {
		c = reload(t)
		c.SetServerOverride(given)
		if got := c.Memory(); got != "hrn:mem:team:m" {
			t.Errorf("--server %q: memory = %q, want the team context's (same host)", given, got)
		}
	}
	c = reload(t)
	c.SetServerOverride("https://api.example.com:8443")
	if got := c.Memory(); got != "" {
		t.Errorf("--server on another port still received the context's memory %q", got)
	}
}

// A context with no server of its own shares the top-level one even when nothing is saved for it: naming the default
// host explicitly must keep its values.
func TestServerlessContextKeepsItsValuesOnTheDefaultHost4385(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_SERVER", "")
	t.Setenv(EnvContext, "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetContext("plain", "memory", "hrn:mem:plain:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("plain"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"flag", "env"} {
		c = reload(t)
		if name == "flag" {
			c.SetServerOverride(DefaultServer)
		} else {
			t.Setenv("AMALIT_SERVER", DefaultServer)
		}
		if got := c.Memory(); got != "hrn:mem:plain:m" {
			t.Errorf("%s naming the default host: memory = %q", name, got)
		}
		t.Setenv("AMALIT_SERVER", "")
	}
}

// config set server refuses a value that cannot name a server (the host rule compares hosts).
func TestSetServerRefusesAValueWithoutAHost4385(t *testing.T) {
	c := ctxFixture(t)
	for _, bad := range []string{"srv.example.com", "ftp://srv.example.com", "https://", "not a url"} {
		if err := c.Set("server", bad); err == nil {
			t.Errorf("Set(server, %q) was accepted", bad)
		}
	}
	if err := c.Set("server", "https://srv.example.com"); err != nil {
		t.Errorf("a full https URL was refused: %v", err)
	}
	if err := c.Set("server", ""); err != nil {
		t.Errorf("clearing the server was refused: %v", err)
	}
}

// BLIND F1/F3: machine-wide keys and the saved context name are not touched by the host rule, and a context whose last
// key was unset is still a context that a later setter may write into.
func TestMachineWideKeysAndAnEmptiedContext4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.Set("skills.installPrompt", "false"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{"", "https://third.example"} {
		c = reload(t)
		c.SetServerOverride(override)
		if c.SkillsInstallPrompt() {
			t.Errorf("override %q: skills.installPrompt reset to its default", override)
		}
		if got, _ := c.Get("skills.installPrompt"); got != "false" {
			t.Errorf("override %q: Get(skills.installPrompt) = %q", override, got)
		}
		if got, _ := c.Get("context"); got != "team" {
			t.Errorf("override %q: Get(context) = %q, want the active name", override, got)
		}
	}
	c = reload(t)
	if err := c.Set("memory", "hrn:mem:t:m"); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).Unset("memory"); err != nil {
		t.Fatal(err)
	}
	if err := reload(t).Unset("server"); err != nil {
		t.Fatal(err)
	}
	// "team" now holds no key at all, yet exists: a setter must still write into it.
	if _, ok := reload(t).Contexts()["team"]; !ok {
		t.Fatal("a context emptied key by key vanished")
	}
	if err := reload(t).Set("memory", "hrn:mem:t:again"); err != nil {
		t.Fatalf("setting into an emptied context: %v", err)
	}
	if got := reload(t).Memory(); got != "hrn:mem:t:again" {
		t.Errorf("memory = %q", got)
	}
}

// `config get context` names the context this process uses, whether the flag, AMALIT_CONTEXT or the saved key chose it.
func TestGetContextNamesTheEffectiveOne4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	c = reload(t)
	if err := c.UseContext("us"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("context"); got != "us" {
		t.Errorf("Get(context) with --context us = %q, want us", got)
	}
}

// Unset into a context another process removed is refused, not recreated (pins the refusal the Set test covers).
func TestUnsetRefusesARemovedContext4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContext("team", "memory", "hrn:mem:t:m"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	stale := reload(t)
	if err := reload(t).RemoveContext("team"); err != nil {
		t.Fatal(err)
	}
	if err := stale.Unset("memory"); err == nil {
		t.Fatal("Unset into a removed context must be refused")
	}
	if _, ok := reload(t).Contexts()["team"]; ok {
		t.Fatal("the removed context came back")
	}
}

// BLIND F3: SetContextValues creates a context only for a caller that gives it a server; a caller that met a context
// removed since it looked is refused, so unset and add --org cannot bring back a context without a server.
func TestSetContextValuesDoesNotRecreateARemovedContext4385(t *testing.T) {
	c := ctxFixture(t)
	stale := reload(t)
	if err := reload(t).RemoveContext("team"); err != nil {
		t.Fatal(err)
	}
	for _, values := range []map[string]string{{"org": "x"}, {"org": ""}} {
		if err := stale.SetContextValues("team", values); err == nil {
			t.Errorf("SetContextValues(%v) into a removed context was accepted", values)
		}
	}
	if _, ok := reload(t).Contexts()["team"]; ok {
		t.Fatal("the removed context came back")
	}
	if err := stale.SetContextValues("team", map[string]string{"server": "https://team.example", "org": "x"}); err != nil {
		t.Errorf("creating a context with a server was refused: %v", err)
	}
	_ = c
}

// BLIND F15: a refused key leaves the whole context as it was.
func TestSetContextValuesIsAllOrNothing4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContextValues("team", map[string]string{"org": "x", "not_a_key": "y"}); err == nil {
		t.Fatal("an unknown key was accepted")
	}
	if got := reload(t).Contexts()["team"]["org"]; got != "" {
		t.Errorf("the good key was written although another was refused: org = %q", got)
	}
}

// BLIND F13: an IPv6 host keeps its brackets' meaning: [::1]:8080 is one host, [::1:8080] is another.
func TestHostOfKeepsIPv6PortsApart4385(t *testing.T) {
	if hostOf("https://[::1]:8080/x") != hostOf("[::1]:8080") {
		t.Error("the same IPv6 host and port read as different hosts")
	}
	if hostOf("https://[::1]:8080") == hostOf("https://[::1:8080]") {
		t.Error("an IPv6 host with a port equals a different IPv6 host")
	}
}

// Every way to clear a context's server is refused while the context holds other settings (BLIND delta: the rule must not
// live only in `context unset`).
func TestEveryServerClearIsRefusedWhileSettingsRemain4385(t *testing.T) {
	c := ctxFixture(t)
	if err := c.SetContextValues("team", map[string]string{"org": "o1"}); err != nil {
		t.Fatal(err)
	}
	active := reload(t)
	if err := active.SetActiveContext("team"); err != nil {
		t.Fatal(err)
	}
	active = reload(t)
	if err := active.Set("server", ""); err == nil {
		t.Error(`Set("server", "") was accepted into a context that holds other settings`)
	}
	if err := active.Unset("server"); err == nil {
		t.Error(`Unset("server") was accepted into a context that holds other settings`)
	}
	if reload(t).Contexts()["team"]["server"] == "" {
		t.Error("the context lost its server")
	}
}

// BLIND delta (P2): the server rule is enforced inside SetContextValues on the reloaded file, so a handle that read the
// context before another process added a setting cannot strip the server from it, and a direct call is guarded too.
func TestSetContextValuesRefusesClearingAServerThatHasSettings4385(t *testing.T) {
	ctxFixture(t)
	stale := reload(t) // read while the context holds a server and nothing else
	if err := reload(t).SetContextValues("team", map[string]string{"org": "o1"}); err != nil {
		t.Fatal(err)
	}
	if err := stale.SetContextValues("team", map[string]string{"server": ""}); err == nil {
		t.Error("a stale handle cleared the server of a context that now holds another setting")
	}
	if err := reload(t).SetContextValues("team", map[string]string{"server": "", "org": ""}); err != nil {
		t.Errorf("clearing the server together with the last other setting was refused: %v", err)
	}
	if got := reload(t).Contexts()["team"]; len(got) != 0 {
		t.Errorf("the context should now be empty, got %v", got)
	}
}
