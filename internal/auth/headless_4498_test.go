package auth

// cli#4498: on a Linux (or other non-darwin, non-windows) host where no browser can open, `auth login` with no
// flag goes to code entry by itself. xdg-open's Start() succeeds on a host with no display (and xdg-open can even
// exit 0 there), so the failure never reaches the open-failure fallback: the decision is made from the environment.
// The tests put a fake xdg-open that exits 0 on PATH, which is exactly the host the issue describes.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/amalitlab/amalit-cli/v2/internal/output"
)

// fakeXdgOpen puts an xdg-open on PATH that records its argument and exits 0, and returns the record's path.
func fakeXdgOpen(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		t.Skip("the default opener on this OS is not xdg-open")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "opened")
	script := "#!/bin/sh\nprintf '%s\\n' \"$1\" >> '" + record + "'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return record
}

// hostEnv sets the three signals the decision reads; "" leaves a variable unset.
func hostEnv(t *testing.T, display, wayland, ssh string) {
	t.Helper()
	for k, v := range map[string]string{"DISPLAY": display, "WAYLAND_DISPLAY": wayland, "SSH_CONNECTION": ssh, "SSH_TTY": "", "BROWSER": ""} {
		t.Setenv(k, v) // restores the original on cleanup
		if v == "" {
			_ = os.Unsetenv(k)
		}
	}
}

// A host with no display, or an SSH session: the default login prints only the code-entry address and takes a
// pasted code, and never starts xdg-open.
func TestLoginGoesToCodeEntryWhereNoBrowserCanOpen_4498(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		display, wayland, ssh string
	}{
		{"no display, not ssh", "", "", ""},
		{"ssh, no display", "", "", "10.0.0.1 5000 10.0.0.2 22"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := fakeXdgOpen(t)
			hostEnv(t, tc.display, tc.wayland, tc.ssh)
			as := newFakeAS(t)
			streams, _, errOut := output.Test()
			tok, err := BrowserStrategy{}.Login(loginCtx(t), LoginOptions{
				ServerURL:  as.server.URL,
				IO:         streams,
				HTTPClient: as.server.Client(),
				ReadCode:   staticCode(as.authCode + "\n"),
			})
			if err != nil {
				t.Fatalf("login: %v\n%s", err, errOut.String())
			}
			if tok == nil || !strings.HasPrefix(tok.AccessToken, "hdr_user_") {
				t.Fatalf("no usable token: %+v", tok)
			}
			if got := printedAuthorizeURL(t, errOut.String()).Query().Get("code_delivery"); got != "page" {
				t.Errorf("the address printed must ask for the code page, code_delivery=%q\n%s", got, errOut.String())
			}
			if n := strings.Count(errOut.String(), "/oauth/authorize?"); n != 1 {
				t.Errorf("exactly one authorize address must be printed, got %d:\n%s", n, errOut.String())
			}
			if tc.ssh != "" && !strings.Contains(errOut.String(), "no display in this SSH session") {
				t.Errorf("an SSH session's reason names it:\n%s", errOut.String())
			}
			if !strings.Contains(errOut.String(), "could not open browser automatically: no display") {
				t.Errorf("the reason must be named on stderr:\n%s", errOut.String())
			}
			time.Sleep(300 * time.Millisecond) // the opener runs on its own: give a wrongly started one time to write
			if b, _ := os.ReadFile(record); len(b) != 0 {
				t.Errorf("no opener may be started where no browser can open, xdg-open got %q", b)
			}
		})
	}
}

// A desktop session (a display, no SSH) still opens the browser and prints the default, loopback address.
func TestLoginStillOpensTheBrowserOnADesktop_4498(t *testing.T) {
	for _, tc := range []struct{ name, display, wayland, ssh string }{
		{"x11", ":0", "", ""},
		{"wayland", "", "wayland-0", ""},
		{"ssh -X: the browser runs here and shows there", ":10.0", "", "10.0.0.1 5000 10.0.0.2 22"},
		{"a stale SSH variable on a desktop session", ":0", "", "10.0.0.1 5000 10.0.0.2 22"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := fakeXdgOpen(t)
			hostEnv(t, tc.display, tc.wayland, tc.ssh)
			as := newFakeAS(t)
			streams, _, errOut := output.Test()
			ctx, cancel := context.WithCancel(loginCtx(t))
			defer cancel()
			go func() { // the fake opener cannot sign in: stop the wait once it has been started
				for ctx.Err() == nil {
					if b, _ := os.ReadFile(record); len(b) != 0 {
						time.Sleep(100 * time.Millisecond)
						cancel()
						return
					}
					time.Sleep(20 * time.Millisecond)
				}
			}()
			_, _ = BrowserStrategy{}.Login(ctx, LoginOptions{
				ServerURL:  as.server.URL,
				IO:         streams,
				HTTPClient: as.server.Client(),
			})
			b, _ := os.ReadFile(record)
			if !strings.Contains(string(b), "/oauth/authorize?") || strings.Contains(string(b), "code_delivery") {
				t.Errorf("xdg-open must get the default authorize address, got %q", b)
			}
			if strings.Contains(errOut.String(), "could not open browser") || strings.Contains(errOut.String(), "code_delivery=page") {
				t.Errorf("a desktop must not take the code-entry path:\n%s", errOut.String())
			}
			if !strings.Contains(errOut.String(), "127.0.0.1") {
				t.Errorf("the default address uses the loopback redirect:\n%s", errOut.String())
			}
		})
	}
}

// The decision itself, per OS and signal. macOS and Windows always have an opener.
func TestBrowserUnavailable_4498(t *testing.T) {
	for _, tc := range []struct {
		name, goos, display, wayland, sshConn, sshTTY string
		unavailable                                   bool
	}{
		{"linux desktop x11", "linux", ":0", "", "", "", false},
		{"linux desktop wayland", "linux", "", "wayland-0", "", "", false},
		{"linux no display", "linux", "", "", "", "", true},
		{"linux ssh, no display", "linux", "", "", "1.2.3.4 1 5.6.7.8 22", "", true},
		{"linux ssh by connection, display forwarded (ssh -X)", "linux", ":10.0", "", "1.2.3.4 1 5.6.7.8 22", "", false},
		{"linux ssh by tty, display forwarded", "linux", ":10.0", "", "", "/dev/pts/3", false},
		{"linux ssh by tty, no display", "linux", "", "", "", "/dev/pts/3", true},
		{"freebsd no display", "freebsd", "", "", "", "", true},
		{"darwin, no signals", "darwin", "", "", "", "", false},
		{"darwin over ssh", "darwin", "", "", "1.2.3.4 1 5.6.7.8 22", "", false},
		{"windows, no signals", "windows", "", "", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostEnv(t, tc.display, tc.wayland, tc.sshConn)
			if tc.sshTTY != "" {
				t.Setenv("SSH_TTY", tc.sshTTY)
			}
			err := browserUnavailable(tc.goos)
			if (err != nil) != tc.unavailable {
				t.Fatalf("browserUnavailable(%s) = %v, want unavailable=%v", tc.goos, err, tc.unavailable)
			}
		})
	}
}

// BROWSER names an opener (a WSL bridge, a terminal browser) that xdg-open honours: it is the override for a host with
// no display.
func TestBrowserUnavailableHonoursBROWSER_4498(t *testing.T) {
	hostEnv(t, "", "", "")
	t.Setenv("BROWSER", "wslview")
	if err := browserUnavailable("linux"); err != nil {
		t.Fatalf("BROWSER set must keep the browser path, got %v", err)
	}
	t.Setenv("BROWSER", "")
	if err := browserUnavailable("linux"); err == nil {
		t.Fatal("an empty BROWSER is not an opener")
	}
}
