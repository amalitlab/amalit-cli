package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

// cli#4007: hadron-server#5900's wakeCeilingAlarmSeconds (whole seconds,
// 600..86400, default 3600; Int! on the read, omit-means-preserve on the
// write), beside the sibling alarm windows. The shared fixture answers 4200,
// not the default, so a hard-coded default cannot pass a read test.

func wakeCeilingSetVars4007(t *testing.T, args ...string) (map[string]any, string) {
	t.Helper()
	calls, out, err := runTeamTask(t, deliveryResponses(), append([]string{"team", "delivery-settings", "set"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range *calls {
		if c.Op == "TeamDeliverySettingsSet" {
			return c.Vars, out
		}
	}
	t.Fatal("no settings mutation")
	return nil, ""
}

func TestWakeCeilingAlarmSendsOnlyItsValue4007(t *testing.T) {
	vars, out := wakeCeilingSetVars4007(t, "--wake-ceiling-alarm-seconds", "7200")
	if len(vars) != 2 || vars["wakeCeilingAlarmSeconds"] != float64(7200) || vars["appRef"] == nil {
		t.Errorf("want only appRef and wakeCeilingAlarmSeconds=7200, sent %v", vars)
	}
	if !strings.Contains(out, "Delivery settings updated.") || strings.Contains(out, "No setting fields supplied") {
		t.Errorf("a set of this flag alone must read as an update: %s", out)
	}
}

// Every sibling alone must leave the key out: a null would not mean "preserve".
func TestWakeCeilingAlarmOmittedNotSent4007(t *testing.T) {
	for _, flag := range []string{"--dark-alarm-window-seconds", "--host-alarm-window-seconds", "--busy-delay-seconds"} {
		vars, _ := wakeCeilingSetVars4007(t, flag, "900")
		if _, present := vars["wakeCeilingAlarmSeconds"]; present || len(vars) != 2 {
			t.Errorf("%s alone sent %v", flag, vars)
		}
	}
}

func TestWakeCeilingAlarmRange4007(t *testing.T) {
	for _, v := range []string{"599", "86401", "0", "-1", "1.5", "abc", "", "null", "default"} {
		t.Run("refuse "+v, func(t *testing.T) {
			calls, _, err := runTeamTask(t, deliveryResponses(), "team", "delivery-settings", "set", "--wake-ceiling-alarm-seconds="+v)
			if err == nil || exitCodeFor(err) != 2 {
				t.Fatalf("%q must exit 2: %v", v, err)
			}
			if !strings.Contains(err.Error(), "--wake-ceiling-alarm-seconds") || !strings.Contains(err.Error(), "600..86400") {
				t.Errorf("the refusal must name the flag and the range 600..86400: %v", err)
			}
			if len(*calls) != 0 {
				t.Errorf("a refused value made %d request(s)", len(*calls))
			}
		})
	}
	for v, want := range map[string]float64{"600": 600, "86400": 86400} {
		t.Run("accept "+v, func(t *testing.T) {
			vars, _ := wakeCeilingSetVars4007(t, "--wake-ceiling-alarm-seconds", v)
			if vars["wakeCeilingAlarmSeconds"] != want {
				t.Errorf("%s not sent: %v", v, vars)
			}
		})
	}
}

func TestWakeCeilingAlarmShownInReads4007(t *testing.T) {
	for _, verb := range []string{"get", "set"} {
		_, out, err := runTeamTask(t, deliveryResponses(), "team", "delivery-settings", verb)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, line := range strings.Split(out, "\n") {
			found = found || (strings.HasPrefix(line, "wake ceiling alarm") && strings.Contains(line, "4200 s"))
		}
		if !found {
			t.Errorf("%s text has no wake ceiling alarm row with 4200 s: %s", verb, out)
		}
		_, out, err = runTeamTask(t, deliveryResponses(), "team", "delivery-settings", verb, "--json")
		if err != nil {
			t.Fatal(err)
		}
		var dto map[string]any
		if err := json.Unmarshal([]byte(out), &dto); err != nil {
			t.Fatal(err)
		}
		if dto["wakeCeilingAlarmSeconds"] != float64(4200) {
			t.Errorf("%s --json wakeCeilingAlarmSeconds = %v, want 4200", verb, dto["wakeCeilingAlarmSeconds"])
		}
	}
}

// The instructed document is a second copy of the mutation: it must carry the
// field too, or --instruction would drop the value silently.
func TestWakeCeilingAlarmRidesTheInstructedWrite4007(t *testing.T) {
	for _, c := range managerCases2448() {
		if c.name != "delivery" {
			continue
		}
		c.args = []string{"team", "delivery-settings", "set", "--wake-ceiling-alarm-seconds", "7200", "--app", app1594}
		calls, _, _, err := managerRun2448(t, c, []string{"--instruction", "task:AT0.1"}, "", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		call := managerWrite2448(t, c, calls, c.op+"Instructed")
		if call.Variables["wakeCeilingAlarmSeconds"] != float64(7200) || len(call.Variables) != 3 {
			t.Errorf("instructed write sent %v", call.Variables)
		}
		return
	}
	t.Fatal("no delivery case")
}
