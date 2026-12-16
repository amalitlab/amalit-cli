package accountusage

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"
)

// LoginRel is the claude CLI's login file, relative to an account's config dir
// (cli#3753). Exactly one value leaves this file's reader:
// claudeAiOauth.refreshTokenExpiresAt, when the login itself lapses. Never
// expiresAt beside it: that is the short-lived access token's, which renews
// itself.
const LoginRel = ".credentials.json"

const maxLoginBytes = 1 << 20

// ErrLoginUnreadable is every failure to read a login's lapse. It carries no
// detail on purpose: the file holds secrets, and a decoder's or the OS's own
// error can quote what it was reading.
var ErrLoginUnreadable = errors.New("login expiry could not be read")

// present records that a key exists and drops its value (even null).
type present bool

func (p *present) UnmarshalJSON([]byte) error { *p = true; return nil }

// rawLogin names the only keys decoded; everything else is dropped unread.
type rawLogin struct {
	LoginEnded present `json:"loginEnded"`
	OAuth      *struct {
		LoginEnded            present  `json:"loginEnded"`
		RefreshTokenExpiresAt *float64 `json:"refreshTokenExpiresAt"` // epoch milliseconds
	} `json:"claudeAiOauth"`
}

// ReadLoginExpiry returns when a claude account's login lapses, as recorded (a
// past time included). ok is false with no error when there is none to report:
// another family, no login file, no claudeAiOauth, or a login marked ended.
func ReadLoginExpiry(a Account) (at time.Time, ok bool, err error) {
	if a.Family != "claude" {
		return time.Time{}, false, nil
	}
	raw, err := readLoginFile(a.ConfigDir)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, ErrLoginUnreadable
	}
	defer clear(raw)
	var l rawLogin
	if json.Unmarshal(raw, &l) != nil {
		return time.Time{}, false, ErrLoginUnreadable
	}
	if l.OAuth == nil || bool(l.LoginEnded) || bool(l.OAuth.LoginEnded) {
		return time.Time{}, false, nil
	}
	ms := l.OAuth.RefreshTokenExpiresAt
	// Whole milliseconds from 2001 to 2100: a smaller value is seconds written
	// by mistake, refused rather than reported as 1970.
	if ms == nil || *ms != math.Trunc(*ms) || *ms < 1e12 || *ms > 4102444800000 {
		return time.Time{}, false, ErrLoginUnreadable
	}
	return time.UnixMilli(int64(*ms)).UTC(), true, nil
}

// readLoginFile reads the regular file LoginRel under dir. The config dir may
// itself be a link (the operator's own path); the login file may not, and the
// file opened must be the one checked.
func readLoginFile(dir string) ([]byte, error) {
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, LoginRel)
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrLoginUnreadable
	}
	f, err := openRollout(home, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	ofi, err := f.Stat()
	if err != nil || !ofi.Mode().IsRegular() || !os.SameFile(fi, ofi) {
		return nil, ErrLoginUnreadable
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxLoginBytes+1))
	if err != nil || len(raw) > maxLoginBytes {
		clear(raw)
		return nil, ErrLoginUnreadable
	}
	return raw, nil
}
