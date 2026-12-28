package cmd

import (
	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/spf13/cobra"
)

// Install at the assembled command tree so generic/kind doors, import (including
// tree imports), replacements and revision restore share the same receipt path.
// Only advice for a node-writing mutation actually selected in that request is
// collected. No read/probe is added and team task warnings keep their own sink.
// Both output modes leave stdout/JSON untouched; advice goes to stderr only.
//
// The set is the mutation roots that carry plain-pin response advice, not every
// mutation whose name contains "Node" (#1152; a new node writer must be classified
// in nodewarnings_inventory_1152_test.go, where each root is pinned by name):
//   - createAssetReferenceNode is in the set (#2470). It writes through the same
//     node write, and the server interpolates the asset's file name unescaped into
//     the reference node's content (hadron-server e096d48b,
//     src/controller/operations/createAssetReferenceNode.ts:156, name at :151;
//     evidence in the #2470 gate), so a file name containing include syntax
//     lands as an include and draws plain-pin advice. Normal file names draw none:
//     the server advises on include detection, not unconditionally.
//   - updateNodeProperties and retireSpec are in the set (cli#3749): both take the
//     authoredWith claim, so both answer node.write.task-used-missing when a worker
//     session names no task (hadron-server#6623, taskUsed.ts).
//   - updateNodeRevision is left out on purpose: it edits a revision's label only
//     and writes no content.
//
// The advice of a write that committed is printed even when the command then fails (a later
// write refused, a batch with a failed entry): the write stands, and the advice is about it
// (cli#4606; before that a failed command printed none). A request that failed files none.
// The rules every writer shares are in cmdutil/writewarnings.go.
func installNodeWriteWarnings(cmd *cobra.Command, f *cmdutil.Factory) {
	if run := cmd.RunE; run != nil {
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			original := cmd.Context()
			ctx, sink := api.WithWarningSinkForFields(original,
				"createNode", "createSpecNode", "createTaskNode", "createReviewNode", "createAssetReferenceNode",
				"updateNode", "updateSpecNode", "updateTaskNode", "updateReviewNode",
				"importNode", "mergeNodes", "cloneNode", "moveNode", "updateNodeData", "updateNodeProperties", "retireSpec", "restoreNode", "restoreNodeRevision",
				"searchReplaceInNodes", "searchReplaceInSpecNodes", "updateNodes")
			cmd.SetContext(ctx)
			defer cmd.SetContext(original)
			err := run(cmd, args)
			// An advisory must never turn a committed write into a failure/retry,
			// including when the diagnostic stream itself cannot be written, and it
			// is shown after a failed command too. The existing link of a warning
			// follows its text (cli#4533, #4606).
			cmdutil.WriteWarnings(f, cmdutil.WarningDTOs(sink.All()))
			return err
		}
	}
	for _, child := range cmd.Commands() {
		installNodeWriteWarnings(child, f)
	}
}
