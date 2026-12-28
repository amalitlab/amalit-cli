//go:build !windows

package team

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/cmdutil"
	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// cli#4578 part 3: a refusal waiting cannot cure is posted once an hour per worker and reason; one a person causes is not.

func stubNotice(t *testing.T) *[]string {
	t.Helper()
	var posts []string
	oldP, oldR := postResetNotice, reportsToName
	postResetNotice = func(_ context.Context, _ *cmdutil.Factory, _ *binding, text string) error {
		posts = append(posts, text)
		return nil
	}
	reportsToName = func(context.Context, *cmdutil.Factory, *binding) string { return "Wolfgang" }
	t.Cleanup(func() { postResetNotice, reportsToName = oldP, oldR })
	return &posts
}

func TestAnUncurableRefusalPostsOnceAnHourPerReason4578(t *testing.T) {
	bound4578(t)
	posts := stubNotice(t)
	io, _, _ := output.Test()
	f := &cmdutil.Factory{IOStreams: io}
	ctx := context.Background()
	noteUncurableRefusal(ctx, f, "unrecognized")
	noteUncurableRefusal(ctx, f, "unrecognized") // staged repeat inside the hour
	if len(*posts) != 1 {
		t.Fatalf("%d posts, want 1", len(*posts))
	}
	p := (*posts)[0]
	if !strings.HasPrefix(p, "@Wolfgang ") || !strings.Contains(p, "Jibril") || !strings.Contains(p, "unrecognized") {
		t.Errorf("addressed to who the worker reports to, naming worker and reason: %q", p)
	}
	noteUncurableRefusal(ctx, f, "probe_failed") // another reason is its own
	if len(*posts) != 2 {
		t.Fatalf("a different reason posts: %d", len(*posts))
	}
	// an hour later, again
	loc, _ := locateBinding(ctx, false)
	_ = withBindingLockAt(loc, func(h cacheHandle) error {
		return writeHandleJSON(h, resetNoticeFile, resetNotices{Version: 1, Last: map[string]time.Time{"unrecognized": time.Now().Add(-61 * time.Minute)}})
	})
	noteUncurableRefusal(ctx, f, "unrecognized")
	if len(*posts) != 3 {
		t.Fatalf("after the hour it posts again: %d", len(*posts))
	}
}

func TestACurableRefusalPostsNothing4578(t *testing.T) {
	bound4578(t)
	posts := stubNotice(t)
	io, _, _ := output.Test()
	for _, r := range []string{"draft", "menu_or_question", "plan_mode", "", "no_binding"} {
		noteUncurableRefusal(context.Background(), &cmdutil.Factory{IOStreams: io}, r)
	}
	if len(*posts) != 0 {
		t.Fatalf("posted %q", *posts)
	}
	for _, r := range []string{"unrecognized", "probe_failed", "orca_unreachable", "no_terminal"} {
		if !uncurableRefusal(r) {
			t.Errorf("%s is one waiting cannot cure", r)
		}
	}
}

func TestTheNoticeCarriesNoScreenTextAndNothingIsPostedWithNoBinding4578(t *testing.T) {
	plainDir1391(t)
	posts := stubNotice(t)
	io, _, _ := output.Test()
	noteUncurableRefusal(context.Background(), &cmdutil.Factory{IOStreams: io}, "unrecognized")
	if len(*posts) != 0 {
		t.Fatalf("posted with no binding: %q", *posts)
	}
}
