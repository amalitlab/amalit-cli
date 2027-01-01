package hostpoller

import (
	"strings"
	"testing"

	"github.com/amalitlab/amalit-cli/v2/internal/delivery"
)

// cli#4789: the end and stop reasons are reported to the server, so a refused binding is named there by its fixed code, never by
// the path or the errno text NotTrusted carries for the operator's terminal.
func TestEndBindingReasonNamesTheCodeNotThePathOrErrno4789(t *testing.T) {
	const path, errno = "/home/worker/work/tree/.git/hadron-team-session.json", "permission denied"
	p := &Poller{}
	p.bound = func(string) delivery.Binding {
		return delivery.Binding{Unusable: true, NotTrusted: path + " is a symbolic link or cannot be opened: " + errno, Code: "open_failed"}
	}
	ok, why := p.endBinding("/home/worker/work/tree", "w", "s")
	if ok {
		t.Fatal("an unusable binding is not an association")
	}
	for _, leak := range []string{path, errno, "/home"} {
		if strings.Contains(why, leak) {
			t.Errorf("the reason %q must not carry %q", why, leak)
		}
	}
	if !strings.Contains(why, "open_failed") {
		t.Errorf("the reason %q names the code", why)
	}
}

func TestUntrustedWhyIsTheCodeOnlyAndEmptyWhenTrusted4789(t *testing.T) {
	if got := untrustedWhy(delivery.Binding{}); got != "" {
		t.Errorf("a trusted binding: %q", got)
	}
	if got := untrustedWhy(delivery.Binding{Unusable: true, NotTrusted: "/p x", Code: "loose_mode"}); got != ": loose_mode" {
		t.Errorf("got %q", got)
	}
	// A refusal with no code still says it was not trusted and leaks nothing.
	if got := untrustedWhy(delivery.Binding{Unusable: true, NotTrusted: "/secret/path"}); strings.Contains(got, "/secret") {
		t.Errorf("no code must not fall back to the path: %q", got)
	}
}
