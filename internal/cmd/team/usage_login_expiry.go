package team

// The login step of `team usage collect` (hadron-cli#3753): after the usage
// records are written, read when each claude login lapses and report it
// (reportAccountLoginExpiry, hadron-server#6309), so the server can warn before
// it does. Nothing here can fail the collect: every outcome is a line on
// stderr and an entry in --json.

import (
	"context"
	"fmt"
	"io"
	"regexp"

	"github.com/Khan/genqlient/graphql"
	"github.com/hadron-memory/hadron-cli/internal/accountusage"
	"github.com/hadron-memory/hadron-cli/internal/api"
	"github.com/hadron-memory/hadron-cli/internal/api/gen"
	"github.com/hadron-memory/hadron-cli/internal/output"
)

// loginExpiryDTO is one claude account's outcome. ExpiresAt is set whenever the
// lapse was read, Reason exactly when Status is failed.
type loginExpiryDTO struct {
	Label     string  `json:"label"`
	Host      string  `json:"host,omitempty"`   // set with Status failed, so a refused account is named in full
	Family    string  `json:"family,omitempty"` // likewise
	Status    string  `json:"status"`           // reported | none | unreadable | failed
	ExpiresAt *string `json:"expiresAt,omitempty"`
	Reason    string  `json:"reason,omitempty"`
}

const (
	loginNotPermitted = "ACCOUNT_LOGIN_NOT_PERMITTED"
	loginLimitReached = "ACCOUNT_LOGIN_LIMIT_REACHED"
	// accountLoginCap is the server's per-App cap (V92, Proposed); the server
	// enforces it, the CLI only names it in a refusal.
	accountLoginCap = 200
	loginNoApp      = "memory-has-no-app"
	// loginTime keeps the milliseconds the file holds.
	loginTime = "2006-01-02T15:04:05.000Z"
)

var serverCodeShape = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// loginReason is the reason class of a failed call: the server's error code, or
// a fixed word. The server's message is never repeated.
func loginReason(err error) string {
	if code := api.ServerCodeOf(err); serverCodeShape.MatchString(code) {
		return code
	}
	return "request-failed"
}

// reportLoginExpiries reports the claude logins among accts, under the names
// their records in this pass carry. The App is the one mem belongs to: never
// the ambient App context, which could file a login under another App.
func reportLoginExpiries(ctx context.Context, client graphql.Client, errOut io.Writer, mem, host string, accts []accountusage.Account) []loginExpiryDTO {
	out := []loginExpiryDTO{}
	appRef, refused := "", ""
	for _, a := range accts {
		if a.Family != "claude" {
			continue
		}
		d := loginExpiryDTO{Label: a.Label, Status: "none"}
		at, ok, err := accountusage.ReadLoginExpiry(a)
		switch {
		case err != nil:
			d.Status = "unreadable"
			_, _ = fmt.Fprintf(errOut, "%s: login expiry could not be read; not reported\n", output.SafeCell(a.Label))
		case ok:
			s := at.Format(loginTime)
			d.ExpiresAt = &s
			if appRef == "" && refused == "" {
				appRef, refused = loginApp(ctx, client, mem)
			}
			if d.Reason = refused; refused == "" {
				in := &gen.ReportAccountLoginExpiryInput{AppRef: appRef, Label: a.Label, Host: host, Family: a.Family, ExpiresAt: s}
				if _, err := gen.ReportAccountLoginExpiry(ctx, client, in); err != nil {
					d.Reason = loginReason(err)
				}
			}
			if d.Reason == "" {
				d.Status = "reported"
				break
			}
			d.Status, d.Host, d.Family = "failed", host, a.Family
			if d.Reason == loginLimitReached {
				// The server's cap, named with its number (V92); the other accounts go on.
				_, _ = fmt.Fprintf(errOut, "%s: login expiry not reported (%s: the App is at its cap of %d account logins; remove one with `hadron team usage login rm`)\n", output.SafeCell(a.Label), d.Reason, accountLoginCap)
			} else if d.Reason != loginNotPermitted {
				_, _ = fmt.Fprintf(errOut, "%s: login expiry not reported (%s)\n", output.SafeCell(a.Label), d.Reason)
			} else if refused == "" {
				// The refusal is about the credential, so no other account is tried.
				refused = loginNotPermitted
				_, _ = fmt.Fprintln(errOut, "a host key may not report a login's expiry; none reported")
			}
		}
		out = append(out, d)
	}
	return out
}

// loginApp is the App the usage memory belongs to, or why there is none.
func loginApp(ctx context.Context, client graphql.Client, mem string) (appRef, reason string) {
	resp, err := gen.TeamMemoryApp(ctx, client, mem)
	if err != nil {
		return "", loginReason(err)
	}
	if resp.Memory == nil || resp.Memory.AppId == nil {
		return "", loginNoApp
	}
	return *resp.Memory.AppId, ""
}
