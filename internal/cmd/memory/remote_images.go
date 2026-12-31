package memory

import (
	"fmt"
	"io"

	"github.com/Khan/genqlient/graphql"
	"github.com/spf13/cobra"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/api/gen"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/exitcode"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// `memory remote-images get|set` (cli#4618; cor:dmo:060:01, hadron-server#9155): a memory's switch for authored
// remote images. The server decides who may change it (the memory's manager, as a person acting as themselves: a worker
// or agent session, an App key, a run and an impersonation are refused, FORBIDDEN, exit 8; someone who cannot manage the
// memory gets not found, exit 4). The CLI does not pre-check: it prints the refusal as sent and never retries it under
// another identity.

// remoteImagesWord is the one positional word of `set`. `on` sends true, `off` false and `default` an explicit null
// (the class default is put back). Nothing else is accepted: no guessing, and the typed word is never echoed.
type remoteImagesWord string

const (
	remoteImagesOn      remoteImagesWord = "on"
	remoteImagesOff     remoteImagesWord = "off"
	remoteImagesDefault remoteImagesWord = "default"
)

func parseRemoteImagesWord(s string) (remoteImagesWord, error) {
	switch w := remoteImagesWord(s); w {
	case remoteImagesOn, remoteImagesOff, remoteImagesDefault:
		return w, nil
	}
	return "", exitcode.Newf(exitcode.Usage, "the value must be one of on, off or default (the word given is not shown). Nothing was sent")
}

// enabled is the wire value: nil is the explicit null of `default`, which the generated client sends as `"enabled": null`
// (the variable carries no omitempty: see memory_remote_images_4618.graphql).
func (w remoteImagesWord) enabled() *bool {
	switch w {
	case remoteImagesOn:
		v := true
		return &v
	case remoteImagesOff:
		v := false
		return &v
	case remoteImagesDefault:
		return nil
	}
	panic("remote-images: a word that parseRemoteImagesWord did not accept")
}

// remoteImagesState is the switch as the server reports it: the value in effect, and whether anyone set it.
type remoteImagesState struct {
	Enabled bool `json:"enabled"`
	IsSet   bool `json:"isSet"`
}

func (s remoteImagesState) String() string {
	src := "class default"
	if s.IsSet {
		src = "set"
	}
	return fmt.Sprintf("%s (%s)", onOff(s.Enabled), src)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// remoteImagesNote is what turning images on does, said wherever `on` is the result or the plan.
const remoteImagesNote = "note: with remote images on, this memory's content may load images from other sites when it is shown."

type remoteImagesGetDTO struct {
	Memory     string `json:"memory"`
	Enabled    *bool  `json:"enabled"`
	IsSet      *bool  `json:"isSet"`
	Unreadable bool   `json:"unreadable"`
}

// remoteImagesSetDTO is `set --json`. enabled/isSet are the final switch (the mutation's own answer; the plan for a dry
// run, where `default` leaves them null because the class default is the server's to compute). previous comes from a read
// just before the write, so changed is advisory under a race, and null when the switch could not be read.
type remoteImagesSetDTO struct {
	Memory   string             `json:"memory"`
	Enabled  *bool              `json:"enabled"`
	IsSet    *bool              `json:"isSet"`
	Previous *remoteImagesState `json:"previous"`
	Changed  *bool              `json:"changed"`
	DryRun   bool               `json:"dryRun"`
}

func newCmdRemoteImages(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remote-images <command>",
		Short: "Show or change whether a memory's authored images may load from other sites",
		Long: `A memory's switch for authored remote images: whether the images its content links
to on other sites load when the content is shown. Each memory has a class
default (on only for a private memory with no App and no Agent; off for every
other class) until someone sets it; an ownership transfer turns it off.

  memory remote-images get <memoryRef>
  memory remote-images set <memoryRef> <on|off|default>`,
		Example: `  amalit memory remote-images get hrn:mem:acme.com:kb
  amalit memory remote-images set hrn:mem:acme.com:kb off --dry-run`,
	}
	cmd.AddCommand(newCmdRemoteImagesGet(f))
	cmd.AddCommand(newCmdRemoteImagesSet(f))
	return cmd
}

func newCmdRemoteImagesGet(f *cmdutil.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "get <memoryRef>",
		Short: "Show a memory's remote-images switch",
		Long: `Show the value in effect and whether anyone set it: "on (set)" or "off (class
default)". A surface that cannot read the switch shows "unreadable" (--json:
enabled and isSet null, unreadable true), never "off".

Reading needs only what reading the memory needs. <memoryRef> is an id, a URN
(hrn:mem:<root>:<slug>) or <org>:<slug>.`,
		Example: `  amalit memory remote-images get hrn:mem:acme.com:kb --json`,
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return exitcode.Newf(exitcode.Usage, "memory remote-images get takes one argument, <memoryRef>. Nothing was sent")
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, args[0])
			if err != nil {
				return err
			}
			urn, state, err := readRemoteImages(cmd, client, memID)
			if err != nil {
				return err
			}
			dto := remoteImagesGetDTO{Memory: urn, Unreadable: state == nil}
			if state != nil {
				dto.Enabled, dto.IsSet = &state.Enabled, &state.IsSet
			}
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error {
				if state == nil {
					_, err := fmt.Fprintln(w, "remote images: unreadable")
					return err
				}
				_, err := fmt.Fprintf(w, "remote images: %s\n", state)
				return err
			})
		},
	}
}

func newCmdRemoteImagesSet(f *cmdutil.Factory) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "set <memoryRef> <on|off|default>",
		Short: "Turn a memory's authored remote images on or off, or put the class default back",
		Long: `Set the memory's remote-images switch. The one word is required:

  on       the memory's content may load images from other sites when it is shown
  off      it may not
  default  put the class default back (an unset switch)

Turning images on lets whoever controls an image address learn when and by whom
the content is read, so it is a change to make on purpose. Nothing is written
without the word, and any other word is refused (exit 2).

Only the memory's manager, as a person acting as themselves, can change it. The
server refuses a worker or agent session, an App key, a run and an impersonation
(FORBIDDEN, exit 8), and answers not found (exit 4) to someone who cannot manage
the memory. The CLI does not check this itself: it prints the server's refusal as
sent and does not retry it. Changing the switch needs no confirmation: each word
is one call from the others. A change writes one audit record (who, when, old,
new); setting the value that is already stored writes nothing. A switch nobody set is
not a stored value: "off" on it stores an explicit off (a change), where "default" on it
changes nothing.

--dry-run reads the current value and prints what set would do, without sending
the change. It does not check that you may write, so the real run can still be
refused.`,
		Example: `  amalit memory remote-images set hrn:mem:acme.com:kb off
  amalit memory remote-images set hrn:mem:acme.com:kb default --dry-run --json`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 2 {
				return exitcode.Newf(exitcode.Usage, "memory remote-images set takes <memoryRef> and one word: on, off or default. Nothing was sent")
			}
			word, err := parseRemoteImagesWord(args[1])
			if err != nil {
				return err
			}
			client, err := f.GraphQLClient()
			if err != nil {
				return err
			}
			memID, err := resolveMemoryID(cmd, client, args[0])
			if err != nil {
				return err
			}
			urn, previous, err := readRemoteImages(cmd, client, memID)
			if err != nil {
				return err
			}
			dto := remoteImagesSetDTO{Memory: urn, Previous: previous, DryRun: dryRun}
			if dryRun {
				// The plan: on and off are known; default leaves enabled null (the class default is the server's to compute).
				if want := word.enabled(); want != nil {
					stored := true
					dto.Enabled, dto.IsSet = want, &stored
				} else {
					unset := false
					dto.IsSet = &unset
				}
				dto.Changed = changedRemoteImages(previous, word)
				return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeRemoteImagesPlan(w, previous, word, dto.Changed) })
			}
			resp, err := gen.SetMemoryAuthoredRemoteImages(cmd.Context(), client, memID, word.enabled())
			if err != nil {
				return api.MapError(err)
			}
			var after *remoteImagesState
			if resp != nil && resp.SetMemoryAuthoredRemoteImages != nil && resp.SetMemoryAuthoredRemoteImages.AuthoredRemoteImages != nil {
				a := resp.SetMemoryAuthoredRemoteImages.AuthoredRemoteImages
				after = &remoteImagesState{Enabled: a.Enabled, IsSet: a.IsSet}
				dto.Enabled, dto.IsSet = &after.Enabled, &after.IsSet
			}
			dto.Changed = changedRemoteImages(previous, word)
			return output.Write(f.IOStreams, f.JSON, dto, func(w io.Writer) error { return writeRemoteImagesResult(w, previous, after, word, dto.Changed) })
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "read the current value and print what set would do, without sending the change (does not check your right to write)")
	return cmd
}

// readRemoteImages reads the memory's urn and switch. A nil state is a surface that cannot read it (the server answers null).
func readRemoteImages(cmd *cobra.Command, client graphql.Client, id string) (string, *remoteImagesState, error) {
	resp, err := gen.MemoryRemoteImagesRead(cmd.Context(), client, id)
	if err != nil {
		return "", nil, api.MapError(err)
	}
	if resp == nil || resp.Memory == nil {
		return "", nil, notFoundMemory()
	}
	var state *remoteImagesState
	if a := resp.Memory.AuthoredRemoteImages; a != nil {
		state = &remoteImagesState{Enabled: a.Enabled, IsSet: a.IsSet}
	}
	return resp.Memory.Urn, state, nil
}

func changedRemoteImages(previous *remoteImagesState, word remoteImagesWord) *bool {
	if previous == nil {
		return nil
	}
	var changed bool
	if want := word.enabled(); want != nil {
		changed = !previous.IsSet || previous.Enabled != *want
	} else {
		changed = previous.IsSet
	}
	return &changed
}

func writeRemoteImagesPlan(w io.Writer, previous *remoteImagesState, word remoteImagesWord, changed *bool) error {
	target := string(word)
	if word == remoteImagesDefault {
		target = "the class default"
	}
	switch {
	case previous == nil:
		fmt.Fprintf(w, "dry run: remote images are unreadable here; set would send %s. Nothing was sent.\n", target)
	case changed != nil && !*changed:
		fmt.Fprintf(w, "dry run: remote images are already %s; set would change nothing. Nothing was sent.\n", previous)
	default:
		fmt.Fprintf(w, "dry run: remote images would change from %s to %s. Nothing was sent.\n", previous, target)
	}
	if word == remoteImagesOn {
		fmt.Fprintln(w, remoteImagesNote)
	}
	_, err := fmt.Fprintln(w, "dry run: your right to write was not checked, so the real run can still be refused.")
	return err
}

func writeRemoteImagesResult(w io.Writer, previous, after *remoteImagesState, word remoteImagesWord, changed *bool) error {
	switch {
	case previous != nil && changed != nil && !*changed:
		fmt.Fprintf(w, "remote images: already %s; nothing changed\n", previous)
	case previous != nil && after != nil:
		fmt.Fprintf(w, "remote images: %s -> %s\n", previous, after)
	case after != nil:
		fmt.Fprintf(w, "remote images: now %s\n", after)
	default:
		fmt.Fprintf(w, "remote images: set to %s (the value in effect was not shown)\n", word)
	}
	if word == remoteImagesOn {
		_, err := fmt.Fprintln(w, remoteImagesNote)
		return err
	}
	return nil
}
