package hostpoller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/hostrelaunch"
)

// cli#4808: each cause of a census result has its own typed code in the reported sentence, from the one table; a probe failure is
// not "unavailable", and neither is reported as the other. The strings are written here on purpose: a change to the table is a
// change to what the server is told, and must be made twice.
func TestEachCensusCauseHasItsOwnCode4808(t *testing.T) {
	rows := []struct {
		name string
		obs  hostrelaunch.Observation
		err  error
		want string
	}{
		{"probe failed on every try (the retry ends in unavailable)", hostrelaunch.Observation{}, errors.New("open /proc/1/cwd: permission denied"), "census_unavailable"},
		{"the host's own context ended (an error the retry passes through)", hostrelaunch.Observation{}, context.Canceled, "census_error"},
		{"census unavailable", hostrelaunch.Observation{}, hostrelaunch.ErrCensusUnavailable, "census_unavailable"},
		{"census unavailable, wrapped as the retry wraps it", hostrelaunch.Observation{}, fmt.Errorf("%w: %v", hostrelaunch.ErrCensusUnavailable, errors.New("x")), "census_unavailable"},
		{"not proven", hostrelaunch.Observation{PIDs: []int{}}, nil, "census_unproven"},
		{"agent found", hostrelaunch.Observation{Proven: true, PIDs: []int{7}}, nil, "agent_found"},
	}
	all := []string{"census_error", "census_unavailable", "census_unproven", "agent_found"}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			p := &Poller{}
			probe := func(context.Context, hostrelaunch.Target) (hostrelaunch.Observation, error) { return r.obs, r.err }
			ctx := context.Background()
			if errors.Is(r.err, context.Canceled) {
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			d := p.proveAgentAbsent(ctx, probe, []string{"/home/w/tree"}).Detail
			for _, code := range all {
				has := strings.Contains(d, "("+code) // the code opens the parenthesis
				if has != (code == r.want) {
					t.Errorf("%q: code %q present=%v, want only %q", d, code, has, r.want)
				}
			}
		})
	}
}

// cli#4814: the two causes read differently to an operator who sees only the words, the codes being unchanged.
func TestCensusErrorAndUnavailableReadDifferently4814(t *testing.T) {
	p := &Poller{}
	detail := func(ctx context.Context, err error) string {
		probe := func(context.Context, hostrelaunch.Target) (hostrelaunch.Observation, error) {
			return hostrelaunch.Observation{}, err
		}
		return p.proveAgentAbsent(ctx, probe, []string{"/home/w/tree"}).Detail
	}
	c, cancel := context.WithCancel(context.Background())
	cancel()
	asError := detail(c, context.Canceled)
	asUnavailable := detail(context.Background(), hostrelaunch.ErrCensusUnavailable)
	strip := func(s, code string) string { return strings.ReplaceAll(s, "("+code+")", "") }
	if strip(asError, "census_error") == strip(asUnavailable, "census_unavailable") {
		t.Errorf("the words alone do not tell the two apart: %q / %q", asError, asUnavailable)
	}
	if !strings.HasSuffix(asError, "(census_error)") || !strings.HasSuffix(asUnavailable, "(census_unavailable)") {
		t.Errorf("the codes must be unchanged: %q / %q", asError, asUnavailable)
	}
}
