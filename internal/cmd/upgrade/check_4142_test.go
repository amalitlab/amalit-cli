package upgrade

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// cli#4142: `team host run` reports at start whether this build is out of date. Check is the one comparison,
// shared with `amalit upgrade`.

func TestCheckOutcomes4142(t *testing.T) {
	for _, tc := range []struct {
		name, version, latest, want string
	}{
		{"older than the latest", "2.0.0", "2.1.0", CheckOutdated},
		{"the latest", "2.1.0", "2.1.0", CheckCurrent},
		{"newer than the latest", "2.2.0", "2.1.0", CheckCurrent},
		{"a patch behind", "2.1.0", "2.1.1", CheckOutdated},
		{"the lookup fails", "2.1.0", "", CheckUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Check(context.Background(), fakeEnv(tc.version, "/x/amalit", tc.latest))
			if got.Outcome != tc.want {
				t.Fatalf("outcome %q, want %q (%+v)", got.Outcome, tc.want, got)
			}
			if got.Current != tc.version {
				t.Errorf("current %q, want %q", got.Current, tc.version)
			}
			if tc.want == CheckUnknown && got.Err == "" {
				t.Error("an unknown outcome names why, in a fixed phrase")
			}
			if tc.want != CheckUnknown && got.Err != "" {
				t.Errorf("err %q on a lookup that worked", got.Err)
			}
		})
	}
}

func TestCheckSkipsABuildThatIsNotAReleaseAndNeverLooksUp4142(t *testing.T) {
	for _, version := range []string{"dev", "v2.0.0-3-gabcdef0", "2.0.0-rc1"} {
		env := fakeEnv(version, "/x/amalit", "9.9.9")
		env.Channel = "" // a dev or checkout build
		env.LatestRelease = func(context.Context) (string, error) {
			t.Errorf("%s: the lookup ran for a build that is not a release", version)
			return "", errors.New("must not be called")
		}
		if got := Check(context.Background(), env); got.Outcome != CheckSkipped {
			t.Errorf("%s: outcome %q, want skipped", version, got.Outcome)
		}
	}
	// A release-shaped version without the release channel is still not compared (a checkout build named by hand).
	env := fakeEnv("2.0.0", "/x/amalit", "9.9.9")
	env.Channel = ""
	env.LatestRelease = func(context.Context) (string, error) { t.Error("looked up"); return "", errors.New("no") }
	if got := Check(context.Background(), env); got.Outcome != CheckSkipped {
		t.Errorf("a release-shaped version off the release channel: %q, want skipped", got.Outcome)
	}
}

func TestCheckAgreesWithThePlanOfUpgrade4142(t *testing.T) {
	for _, tc := range []struct{ version, latest string }{{"2.0.0", "2.1.0"}, {"2.1.0", "2.1.0"}, {"2.3.0", "2.1.0"}} {
		env := fakeEnv(tc.version, "/x/amalit", tc.latest)
		upToDate := plan(context.Background(), env).UpToDate
		got := Check(context.Background(), env).Outcome
		if upToDate == nil || (*upToDate && got != CheckCurrent) || (!*upToDate && got != CheckOutdated) {
			t.Errorf("%s vs %s: upgrade says upToDate=%v, Check says %q", tc.version, tc.latest, upToDate, got)
		}
	}
}

// The start-up check runs before any host polls, so a stalled GitHub must not hold it: the lookup is bounded by
// its own timeout and the check answers unknown.
func TestLatestReleaseLookupIsBoundedAndCheckAnswersUnknown4142(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	oldURL, oldTimeout := ReleaseAPIURL, lookupTimeout
	ReleaseAPIURL, lookupTimeout = srv.URL, 100*time.Millisecond
	defer func() { ReleaseAPIURL, lookupTimeout = oldURL, oldTimeout }()
	env := fakeEnv("2.0.0", "/x/amalit", "9.9.9")
	env.LatestRelease = func(ctx context.Context) (string, error) { return lookupLatestRelease(ctx, srv.Client()) }
	start := time.Now()
	got := Check(context.Background(), env)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("a stalled GitHub held the check for %v", elapsed)
	}
	if got.Outcome != CheckUnknown || got.Err == "" {
		t.Errorf("a lookup that times out is unknown with a phrase: %+v", got)
	}
}
