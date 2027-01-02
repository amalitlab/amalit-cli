package team

import (
	"context"
	"fmt"
	"io"
	"regexp"

	"github.com/Khan/genqlient/graphql"

	"github.com/amalitlab/amalit-cli/v2/internal/api"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// familyNoteMaxRunes bounds the note printed: a server's text is one warning line, not a page.
const familyNoteMaxRunes = 600

// printFamilyNote is the warning the server's Session.familyNote becomes (cli#4827, amalit-server#10032): one line on stderr,
// human output only. The note comes from a server, so every control and format character is neutralised (output.SafeLine) and
// it cannot forge a line or recolour the terminal. It never fails the command: what was asked has already succeeded.
func printFamilyNote(errOut io.Writer, jsonMode bool, note *string) {
	if jsonMode || note == nil || *note == "" {
		return
	}
	fmt.Fprintf(errOut, "warning: %s\n", output.SafeLine(*note, familyNoteMaxRunes))
}

// withFamilyNoteFallback wraps a client for the two writes that select Session.familyNote: a server older than the field
// refuses the whole document at validation, before anything runs. Only then, and only when every error is that validation
// refusal of `familyNote` (beside the credential fields the same bind may select), is the same request sent once more without
// the field. Nothing was executed the first time, so the retry is not a second write. The command then works as it did, with no
// note. Any other refusal is returned as it came.
func withFamilyNoteFallback(inner graphql.Client) graphql.Client {
	return familyNoteFallback{inner: inner}
}

type familyNoteFallback struct{ inner graphql.Client }

var familyNoteLine = regexp.MustCompile(`(?m)^[ \t]*familyNote[ \t]*\r?\n`)

func (c familyNoteFallback) MakeRequest(ctx context.Context, req *graphql.Request, resp *graphql.Response) error {
	data := resp.Data
	err := c.inner.MakeRequest(ctx, req, resp)
	if err == nil || (req.OpName != "StartTeamSession" && req.OpName != "UpdateTeamSession") ||
		!api.IsFrameworkValidationRejectingSuccessor(err, "familyNote", []string{"credential", "credentialAccepted"}, nil) {
		return err
	}
	stripped := *req
	stripped.Query = familyNoteLine.ReplaceAllString(req.Query, "")
	if stripped.Query == req.Query {
		return err
	}
	// the refusal's `"data": null` replaced the destination the generated code decodes into: put it back
	resp.Data, resp.Errors = data, nil
	return c.inner.MakeRequest(ctx, &stripped, resp)
}
