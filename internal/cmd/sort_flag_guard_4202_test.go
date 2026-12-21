package cmd

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

// A --sort flag registered with StringSliceVar drops an empty value, so `--sort ""` sends no sort and exits 0
// (amalit-cli#4191). StringArrayVar keeps it for the parser to refuse. This holds every command to that
// (amalit-cli#4202).

// stringSliceSortFlags walks a command tree and returns the path of every command whose --sort is a stringSlice,
// with the number of list-valued --sort flags it met.
func stringSliceSortFlags(root *cobra.Command) (bad []string, seen int) {
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		// LocalFlags is the flags a command declares itself, persistent ones included.
		if f := c.LocalFlags().Lookup("sort"); f != nil {
			if f.Value.Type() != "string" {
				seen++
			}
			if f.Value.Type() == "stringSlice" {
				bad = append(bad, c.CommandPath())
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return bad, seen
}

func TestNoSortFlagIsAStringSlice4202(t *testing.T) {
	f, _ := testFactory(t)
	bad, seen := stringSliceSortFlags(NewRootCmd(f))
	for _, path := range bad {
		t.Errorf("%s: register --sort with StringArrayVar, not StringSliceVar: a slice drops an empty value (amalit-cli#4191)", path)
	}
	// The four sorted lists of cli#4126, at least: a walk that stopped short would pass vacuously.
	if seen < 4 {
		t.Errorf("the walk met %d list-valued --sort flags, want at least 4", seen)
	}
}

// The guard itself: a stringSlice --sort, local or persistent and below the first level, is reported.
func TestStringSliceSortFlagsReportsThem4202(t *testing.T) {
	var s []string
	root := &cobra.Command{Use: "x"}
	group := &cobra.Command{Use: "group"}
	local := &cobra.Command{Use: "local"}
	local.Flags().StringSliceVar(&s, "sort", nil, "")
	persistent := &cobra.Command{Use: "persistent"}
	persistent.PersistentFlags().StringSliceVar(&s, "sort", nil, "")
	array := &cobra.Command{Use: "array"}
	array.Flags().StringArrayVar(&s, "sort", nil, "")
	named := &cobra.Command{Use: "named"}
	named.Flags().StringSliceVar(&s, "sort-by", nil, "")
	group.AddCommand(local, named, persistent, array)
	root.AddCommand(group)

	bad, seen := stringSliceSortFlags(root)
	if want := []string{"x group local", "x group named", "x group persistent"}; !reflect.DeepEqual(bad, want) || seen != 4 {
		t.Errorf("bad = %v (seen %d), want %v (seen 4)", bad, seen, want)
	}
}
