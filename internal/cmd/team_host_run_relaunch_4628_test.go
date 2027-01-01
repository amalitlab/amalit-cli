package cmd

import (
	"strings"
	"testing"
)

// amalit-cli#4628 slice 3, gate condition (g): `host run` says worker.relaunch is on when the host file declares it,
// and no longer warns that it has no handler; every other declared name still earns the warning.
func TestHostRunSaysRelaunchIsOnAndStillWarnsAboutAnUnknownName4628(t *testing.T) {
	cfg := writeHostConfig(t, "capabilities: [worker.relaunch, worker.future-test]\n")
	srv, _ := hostServerFake(t, map[string]string{
		"RegisterHost":      `{"errors":[{"message":"no host scope","extensions":{"code":"APP_KEY_SCOPE_REQUIRED"}}],"data":null}`,
		"HostRegistrations": `{"data":{"hostRegistrations":[]}}`,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "run", "--once", "--config", cfg, "--server", srv.URL})
	_ = root.Execute()
	got := f.IOStreams.ErrOut.(*strings.Builder).String()
	if !strings.Contains(got, "capability worker.relaunch: on\n") {
		t.Errorf("host run must say worker.relaunch is on:\n%s", got)
	}
	if strings.Contains(got, `"worker.relaunch" has no handler`) {
		t.Errorf("worker.relaunch has a handler now; it must not be warned about:\n%s", got)
	}
	if !strings.Contains(got, `warning: declared capability "worker.future-test" has no handler`) {
		t.Errorf("an unknown declared name must still warn:\n%s", got)
	}
}

func TestHostRunSaysNothingOfRelaunchWhenNotDeclared4628(t *testing.T) {
	cfg := writeHostConfig(t, "")
	srv, _ := hostServerFake(t, map[string]string{
		"RegisterHost":      `{"errors":[{"message":"no host scope","extensions":{"code":"APP_KEY_SCOPE_REQUIRED"}}],"data":null}`,
		"HostRegistrations": `{"data":{"hostRegistrations":[]}}`,
	})
	f, _ := testFactory(t)
	root := NewRootCmd(f)
	root.SetArgs([]string{"team", "host", "run", "--once", "--config", cfg, "--server", srv.URL})
	_ = root.Execute()
	if got := f.IOStreams.ErrOut.(*strings.Builder).String(); strings.Contains(got, "worker.relaunch") {
		t.Errorf("a host that does not declare worker.relaunch must not mention it:\n%s", got)
	}
}
