// Package bindingcache is the one reader of a worker's session binding cache: the file `amalit team session start` writes
// (hadron-team-session.json) in a worktree's git dir, or in a plain directory's own .hadron-team/, and the small files that
// sit beside it. The readers that ACT on what they read (the deliverer typing into a terminal, the host poller stopping or
// relaunching, the duplicate-tab sweep closing tabs) and the ones that only label all go through here, so a planted,
// loose-mode, foreign-owned or swapped-in file is judged the same way everywhere (cli#4763, #4765, #4769, #4771).
//
// A plain directory's cache is judged from the descriptors it is opened through, without following a link: the directory and
// the file must be the real thing, owned by the reader's effective uid and (strict) not writable by group or others. A git
// dir is the same user's and git guards it, so a git-dir file is only read bounded, non-blocking and regular (a FIFO there is
// refused, not waited on); that is not a security boundary.
//
// A file that fails the judgement is an *Untrusted error, never os.ErrNotExist: a caller must not read it as "no binding" or
// as a free worktree. The owner is compared with the EFFECTIVE uid, so a process run as root or another service user refuses
// a worker user's cache, and says so with both uids.
package bindingcache

import (
	"errors"
	"fmt"
	"strings"
)

// FileName is the session binding's file name; PlainDirName is a plain directory's cache directory, in the working
// directory only (a cache is never found in a parent).
const (
	FileName     = "hadron-team-session.json"
	PlainDirName = ".hadron-team"
)

// Kind is why a file was not believed, set where the *Untrusted is built (cli#4783). The zero Kind is "untrusted".
type Kind string

// The kinds, which are also the fixed codes Code() returns.
const (
	KindForeignOwner Kind = "foreign_owner"
	KindLooseMode    Kind = "loose_mode"
	KindLink         Kind = "link"
	KindNotRegular   Kind = "not_regular"
	KindOversize     Kind = "oversize"
	KindOpenFailed   Kind = "open_failed"
)

// Untrusted is a file, or the directory it is in, that was found and is not believed. Why names the check that failed, in the
// words the callers' tests and help use; FileUID and ReaderUID are set for an owner mismatch and -1 otherwise.
type Untrusted struct {
	Path      string
	Kind      Kind
	Why       string
	FileUID   int
	ReaderUID int
}

func (e *Untrusted) Error() string {
	if e.FileUID >= 0 {
		return fmt.Sprintf("%s is owned by another user (uid %d, read as uid %d)", e.Path, e.FileUID, e.ReaderUID)
	}
	return e.Path + " " + e.Why
}

// Code is why the file was not believed, as a fixed code that names neither a path nor any content, for the places that may
// say a reason and nothing else: foreign_owner, loose_mode, link, not_regular, oversize, or untrusted (anything else).
func (e *Untrusted) Code() string {
	switch {
	case e.FileUID >= 0:
		return "foreign_owner"
	case strings.Contains(e.Why, "written by group or others"):
		return "loose_mode"
	case strings.Contains(e.Why, "symbolic link"):
		return "link"
	case strings.Contains(e.Why, "not a regular") || strings.Contains(e.Why, "not a directory"):
		return "not_regular"
	case strings.Contains(e.Why, "larger than"):
		return "oversize"
	}
	return "untrusted"
}

// IsUntrusted reports whether err is, or wraps, an *Untrusted.
func IsUntrusted(err error) (*Untrusted, bool) {
	var u *Untrusted
	if errors.As(err, &u) {
		return u, true
	}
	return nil, false
}

func untrusted(path, why string) error {
	return &Untrusted{Path: path, Why: why, FileUID: -1, ReaderUID: -1}
}

// Reader reads with a uid to compare owners with; the zero Reader uses the process's effective uid. A test builds one with a
// different UID: the uid is a field of a reader a package holds unexported, never a global any caller can set.
type Reader struct {
	UID func() int
}
