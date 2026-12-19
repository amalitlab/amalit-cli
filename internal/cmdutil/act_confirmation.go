package cmdutil

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/exitcode"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// cli#3936 (hadron-server#6560): where the server's passkey switches are on, creating an API token, deleting an
// account and granting the organization OWNER role are not done in the call. The server stages a request and refuses
// with a code; the person completes the act on a server page with their passkey. These are the codes of that answer.
const (
	// codeConfirmationRequired carries extensions.requestId and extensions.ceremonyUrl when a person acting as themselves
	// asked: the act is staged. With no id and no link the caller cannot confirm (a worker session, an App key, a run
	// or an impersonation) and nothing was staged.
	codeConfirmationRequired = "PASSKEY_CONFIRMATION_REQUIRED"
	// codeRegistrationRequired: the person has no passkey; nothing was staged.
	codeRegistrationRequired = "PASSKEY_REGISTRATION_REQUIRED"
	// codePasskeyCoolingOff: every live passkey of the person is still in its first-passkey window, so the door
	// refuses at once with extensions.windowEndsAt and stages nothing (hadron-server#7225).
	codePasskeyCoolingOff = "PASSKEY_COOLING_OFF"
	// codeConfirmationLimit: a further open request of one person is refused; nothing was staged.
	codeConfirmationLimit = "ACT_CONFIRMATION_LIMIT"
)

// stagedAct is an act the server staged instead of doing. It is an exit-5 refusal (a state no retry changes, as a
// staged secret change is) that also hands the root renderer the two values a script needs, so --json carries them
// exactly as the server sent them.
type stagedAct struct {
	error
	requestID, link string
}

func (s *stagedAct) Unwrap() error { return s.error }

// StagedActConfirmation is read by the root error renderer: the request id and the link exactly as the server sent
// them (the text is neutralised, these are not).
func (s *stagedAct) StagedActConfirmation() (requestID, link string) { return s.requestID, s.link }

// ConfirmableActError maps the error of a door the server may stage for a passkey confirmation. `what` names the act in
// the gerund ("creating the API token"); `after` is what the command adds to the pending text (what the page shows).
// An error that is not one of the confirmation answers goes to `fallback`, so a command keeps the mapping it had.
//
// Only an answer that is the WHOLE refusal, at the mutation's own level and not inside a non-200 envelope, is claimed.
// A mixed envelope, a result field failing beneath the mutation or a gateway's 5xx proves nothing about what the
// server staged, so it maps as any other error.
func ConfirmableActError(err error, what, after string, fallback func(error) error) error {
	if err == nil {
		return nil
	}
	switch {
	case api.OnlyErrorCodesAtRoot(err, codeConfirmationRequired):
		id, _ := api.ErrorCodeExtension(err, codeConfirmationRequired, "requestId")
		if strings.TrimSpace(id) == "" {
			return api.WithServerCode(exitcode.Newf(exitcode.Usage,
				"%s: the server asks for a passkey confirmation, which only a person signed in as themselves can give (hadron auth login), not a worker session, an App key, a run or an impersonation. Nothing was done.", what), err)
		}
		link, _ := api.ErrorCodeExtension(err, codeConfirmationRequired, "ceremonyUrl")
		return api.WithServerCode(&stagedAct{
			error:     exitcode.New(exitcode.Conflict, errors.New(pendingText(what, after, id, link))),
			requestID: id,
			link:      link,
		}, err)
	case api.OnlyErrorCodesAtRoot(err, codeRegistrationRequired):
		return api.WithServerCode(exitcode.Newf(exitcode.Forbidden,
			"%s: you have no passkey registered, so it cannot be confirmed. Register a passkey in your account settings in the portal first, then run this again. Nothing was done.", what), err)
	case api.OnlyErrorCodesAtRoot(err, codePasskeyCoolingOff):
		when := "when it ends"
		if ends, _ := api.ErrorCodeExtension(err, codePasskeyCoolingOff, "windowEndsAt"); strings.TrimSpace(ends) != "" {
			when = "after " + output.SafeCell(ends)
		}
		return api.WithServerCode(exitcode.Newf(exitcode.Forbidden,
			"%s: your passkey was added recently and is still in its waiting period, so the confirmation cannot be started yet. Try again %s. Nothing was done.", what, when), err)
	case api.OnlyErrorCodesAtRoot(err, codeConfirmationLimit):
		return api.WithServerCode(exitcode.Newf(exitcode.Conflict,
			"too many confirmation requests are already open for you, so %s was not staged. Complete one on its link or wait for them to expire, then run this again. Nothing was done.", what), err)
	}
	return fallback(err)
}

// pendingText is the text-mode refusal of a staged act. The link is printed exactly as returned, or withheld when it
// could act on a terminal (--json then carries it).
func pendingText(what, after, id, link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pending, not done: %s waits until you confirm it with a passkey\n", what)
	fmt.Fprintf(&b, "request id: %s\n", output.SafeCell(id))
	switch {
	case strings.TrimSpace(link) == "":
		// A request with no link is the server's defect, not something the person can finish: nothing will happen, so
		// say so and never build the page's address from the id (the address is the server's, in ceremonyUrl only).
		b.WriteString("link: none was returned, so nothing will happen on this request and it cannot be completed from here\n")
		b.WriteString("It expires on its own; run the command again, or report it if it keeps happening.")
		return b.String()
	case UnsafeForTerminal(link):
		b.WriteString("link: contains control or format characters and is not printed as text\n")
		b.WriteString("Read the link with --json, open it in a browser and approve it with your own passkey; hadron never completes it. ")
	default:
		fmt.Fprintf(&b, "link: %s\n", link)
		b.WriteString("Open the link in a browser and approve it with your own passkey; hadron never completes it. ")
	}
	if after != "" {
		b.WriteString(after)
		b.WriteString(" ")
	}
	b.WriteString("The request expires if it is left open.")
	return b.String()
}
