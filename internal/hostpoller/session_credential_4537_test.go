package hostpoller

import (
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/sessioncred"
)

// cli#4537: the host hands a launched agent its host id beside the grant (to redeem it with no bearer) and a relaunched agent
// its session's kept credential, from outside the model; none of the three passes through the host's own environment.

func specFor4537(t *testing.T, launched launchedFor, grant string) OrcaLaunchSpec {
	t.Helper()
	w := WorkerConfig{DiskTmp: t.TempDir() + "/disk"}
	spec, err := orcaProfileLaunchSpec("iris", launched, w, t.TempDir(), grant, "", LauncherProfile{Family: "claude", Mode: ModeLong, Account: "a"}, AccountProfile{Bin: "claude-holger"}, Bind{})
	if err != nil {
		t.Fatal(err)
	}
	return spec
}

func TestGrantedLaunchCarriesTheHostsOwnID4537(t *testing.T) {
	spec := specFor4537(t, launchedFor{HostID: "host-1"}, "grant-x")
	if v, n := envValue(spec.Env, sessioncred.EnvHostID); n != 1 || v != "host-1" {
		t.Errorf("a granted launch must carry its host's id once, got %q (%d)", v, n)
	}
	if _, n := envValue(specFor4537(t, launchedFor{HostID: "host-1"}, "").Env, sessioncred.EnvHostID); n != 0 {
		t.Errorf("the host id rides only beside a grant")
	}
	if _, n := envValue(specFor4537(t, launchedFor{}, "grant-x").Env, sessioncred.EnvHostID); n != 0 {
		t.Errorf("a host with no registered id passes none: it is never guessed")
	}
}

func TestRelaunchHandsOverTheAcceptedCredentialOnly4537(t *testing.T) {
	old := loadSessionCredential
	t.Cleanup(func() { loadSessionCredential = old })
	loadSessionCredential = func(server, session, worker string) (string, bool) {
		if server == "https://h.invalid" && session == "s1" {
			return "hdr_wsc_HANDOVER", true
		}
		return "", false
	}
	spec := specFor4537(t, launchedFor{WorkerID: "w1", Server: "https://h.invalid", SessionID: "s1"}, "")
	if v, n := envValue(spec.Env, sessioncred.EnvCredential); n != 1 || v != "hdr_wsc_HANDOVER" {
		t.Errorf("credential not handed over: %q (%d)", v, n)
	}
	if v, n := envValue(spec.Env, sessioncred.EnvSession); n != 1 || v != "s1" {
		t.Errorf("session id not handed over: %q (%d)", v, n)
	}
	for name, l := range map[string]launchedFor{
		"another session": {WorkerID: "w1", Server: "https://h.invalid", SessionID: "s2"},
		"another server":  {WorkerID: "w1", Server: "https://other.invalid", SessionID: "s1"},
		"no session":      {WorkerID: "w1", Server: "https://h.invalid"},
	} {
		got := specFor4537(t, l, "")
		if _, n := envValue(got.Env, sessioncred.EnvCredential); n != 0 {
			t.Errorf("%s: a credential must not be handed over", name)
		}
	}
}

func TestSessionCredentialVariablesNeverPassThroughTheHostEnvironment4537(t *testing.T) {
	env := agentEnv([]string{sessioncred.EnvCredential + "=hdr_wsc_X", sessioncred.EnvSession + "=s1", sessioncred.EnvHostID + "=h", "PATH=/bin"}, "")
	for _, name := range []string{sessioncred.EnvCredential, sessioncred.EnvSession, sessioncred.EnvHostID} {
		if _, n := envValue(env, name); n != 0 {
			t.Errorf("%s leaked through the host's environment: %q", name, env)
		}
	}
	if _, n := envValue(env, "PATH"); n != 1 {
		t.Errorf("an ordinary variable must pass")
	}
}

// The real loader (not the test seam) hands over only an accepted credential of the very session and server.
func TestRealLoaderHandsOverOnlyAnAcceptedRecord4537(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	st, err := sessioncred.Default()
	if err != nil {
		t.Fatal(err)
	}
	for id, accepted := range map[string]bool{"s-ok": true, "s-off": false} {
		if err := st.Save(sessioncred.Record{SessionID: id, WorkerID: "w", AppID: "a", Server: "https://h.invalid", Accepted: accepted, Credential: sessioncred.NewSecret("hdr_wsc_REAL" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok := loadSessionCredential("https://h.invalid", "s-ok", "w"); !ok || v != "hdr_wsc_REALs-ok" {
		t.Errorf("an accepted record must be handed over, got %q %v", v, ok)
	}
	if _, ok := loadSessionCredential("https://h.invalid", "s-off", "w"); ok {
		t.Errorf("a record the server did not accept must not be handed over")
	}
	if _, ok := loadSessionCredential("https://h.invalid", "s-ok", ""); ok {
		t.Errorf("a relaunch that names no worker must not be handed a credential")
	}
	if _, ok := loadSessionCredential("https://h.invalid", "s-ok", "another-worker"); ok {
		t.Errorf("a record of another worker must not be handed over")
	}
	if _, ok := loadSessionCredential("https://other.invalid", "s-ok", "w"); ok {
		t.Errorf("a record for another server must not be handed over")
	}
}
