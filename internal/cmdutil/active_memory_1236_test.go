package cmdutil

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

const activeMem1236 = "hrn:mem:acme.com:notes"

// factory1236 is a Factory over a temp config that holds active as `memory set-active` would.
func factory1236(t *testing.T, active string) (*Factory, *strings.Builder) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AMALIT_CONTEXT", "")
	if active != "" {
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.Set("memory", active); err != nil {
			t.Fatal(err)
		}
	}
	io, _, _ := output.Test()
	errOut := &strings.Builder{}
	io.ErrOut = errOut
	return &Factory{IOStreams: io, ConfigFn: config.Load}, errOut
}

// cmd1236 has the -m flag the in-set commands carry; changed marks it as passed.
func cmd1236(value string, changed bool) (*cobra.Command, *string) {
	var memory string
	c := &cobra.Command{Use: "x"}
	c.Flags().StringVarP(&memory, "memory", "m", "", "")
	if changed {
		_ = c.Flags().Set("memory", value)
	}
	return c, &memory
}

func TestMemoryOrActive1236(t *testing.T) {
	const note = "note: using active memory " + activeMem1236 + " (amalit memory set-active)\n"
	const qualified = "hrn:node:acme.com:other:findings:x"
	cases := []struct {
		name     string
		active   string
		flag     string
		changed  bool
		refs     []string
		want     string
		wantNote bool
	}{
		{"-m wins over the active memory, no note", activeMem1236, "hrn:mem:acme.com:kb", true, []string{"a:b"}, "hrn:mem:acme.com:kb", false},
		{"a bare loc takes the active memory, with the note", activeMem1236, "", false, []string{"a:b"}, activeMem1236, true},
		{"no refs (a write target) takes it too", activeMem1236, "", false, nil, activeMem1236, true},
		{"a qualified URN keeps its own memory: no default, no note", activeMem1236, "", false, []string{qualified}, "", false},
		{"a node id keeps its own node: no default, no note", activeMem1236, "", false, []string{"01a0668efbf67f5d92da61e77d3809c5"}, "", false},
		{"one bare loc among qualified refs is enough to use it", activeMem1236, "", false, []string{qualified, "a:b"}, activeMem1236, true},
		{"nothing saved: today's behaviour", "", "", false, []string{"a:b"}, "", false},
		{"-m passed but empty stays the command's to refuse", activeMem1236, "", true, []string{"a:b"}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, errOut := factory1236(t, tc.active)
			cmd, memory := cmd1236(tc.flag, tc.changed)
			if got := MemoryOrActive(f, cmd, *memory, tc.refs...); got != tc.want {
				t.Fatalf("memory = %q, want %q", got, tc.want)
			}
			wantNote := ""
			if tc.wantNote {
				wantNote = note
			}
			if errOut.String() != wantNote {
				t.Fatalf("stderr = %q, want %q", errOut.String(), wantNote)
			}
		})
	}
}

func TestMemoriesOrActive1236(t *testing.T) {
	f, errOut := factory1236(t, activeMem1236)
	cmd, _ := cmd1236("", false)
	if got := MemoriesOrActive(f, cmd, nil); len(got) != 1 || got[0] != activeMem1236 {
		t.Fatalf("none given: %v", got)
	}
	if !strings.Contains(errOut.String(), "using active memory "+activeMem1236) {
		t.Fatalf("no note: %q", errOut.String())
	}
	errOut.Reset()
	if got := MemoriesOrActive(f, cmd, []string{"hrn:mem:acme.com:kb", "hrn:mem:acme.com:two"}); len(got) != 2 || got[0] != "hrn:mem:acme.com:kb" {
		t.Fatalf("-m given must be kept as typed: %v", got)
	}
	if errOut.Len() != 0 {
		t.Fatalf("a note for an explicit -m: %q", errOut.String())
	}
}

func TestInMemory1236(t *testing.T) {
	if got := InMemory("node a:b", activeMem1236, "a:b"); got != "node a:b in memory "+activeMem1236 {
		t.Fatalf("a bare loc names the memory: %q", got)
	}
	if got := InMemory("node hrn:node:acme.com:other:x", activeMem1236, "hrn:node:acme.com:other:x"); got != "node hrn:node:acme.com:other:x" {
		t.Fatalf("a qualified URN names its own memory: %q", got)
	}
	if got := InMemory("node a:b", "", "a:b"); got != "node a:b" {
		t.Fatalf("no memory resolved: %q", got)
	}
}
