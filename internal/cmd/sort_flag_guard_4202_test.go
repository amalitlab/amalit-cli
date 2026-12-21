package cmd

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// A --sort flag registered with StringSliceVar drops an empty value, so `--sort ""` sends no sort and exits 0
// (amalit-cli#4191). StringArrayVar keeps it for the parser to refuse. This holds every command to that
// (amalit-cli#4202).

// stringSliceSortFlags walks a command tree. It returns the path of every command that has a stringSlice flag
// with "sort" in its name, and of every command whose --sort is list-valued. A sort flag named without "sort"
// (say --order-by) is not recognised; none exists.
func stringSliceSortFlags(root *cobra.Command) (bad, lists []string) {
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		// LocalFlags is the flags a command declares itself, persistent ones included.
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !strings.Contains(f.Name, "sort") {
				return
			}
			if f.Name == "sort" && f.Value.Type() != "string" {
				lists = append(lists, c.CommandPath())
			}
			if f.Value.Type() == "stringSlice" {
				bad = append(bad, c.CommandPath())
			}
		})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return bad, lists
}

func TestNoSortFlagIsAStringSlice4202(t *testing.T) {
	f, _ := testFactory(t)
	bad, lists := stringSliceSortFlags(NewRootCmd(f))
	for _, path := range bad {
		t.Errorf("%s: register a sort flag with StringArrayVar, not StringSliceVar: a slice drops an empty value (amalit-cli#4191)", path)
	}
	// The four sorted lists of cli#4126, by name (cli#4241): a walk that lost one of them would pass vacuously.
	for _, path := range []string{"amalit asset list", "amalit team session list", "amalit team task list", "amalit usage events"} {
		if !slices.Contains(lists, path) {
			t.Errorf("the walk did not meet %q with a list-valued --sort (met %v)", path, lists)
		}
	}
}

// The guard itself: a stringSlice sort flag, local or persistent, under either name and below the first level,
// is reported.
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

	bad, lists := stringSliceSortFlags(root)
	if want := []string{"x group local", "x group named", "x group persistent"}; !reflect.DeepEqual(bad, want) || len(lists) != 3 {
		t.Errorf("bad = %v, lists = %v, want bad %v and 3 list-valued --sort flags", bad, lists, want)
	}
}
