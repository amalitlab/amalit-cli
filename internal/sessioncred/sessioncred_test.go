package sessioncred

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	credA = "hdr_wsc_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	credB = "hdr_wsc_BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	srv   = "https://hadron.example"
)

func rec(session, worker string, cred string, accepted bool) Record {
	return Record{SessionID: session, WorkerID: worker, AppID: "app1", Server: srv, Accepted: accepted, Credential: NewSecret(cred)}
}

func newStore(t *testing.T) *Store {
	return &Store{Dir: filepath.Join(t.TempDir(), "session-credentials")}
}

// The secret never prints, whatever the verb, the logger or the marshaller.
func TestASecretNeverPrints4537(t *testing.T) {
	s := NewSecret(credA)
	r := rec("s1", "w1", credA, true)
	for name, got := range map[string]string{
		"%s": fmt.Sprintf("%s", s), "%v": fmt.Sprintf("%v", s), "%+v": fmt.Sprintf("%+v", s), "%#v": fmt.Sprintf("%#v", s),
		"%q": fmt.Sprintf("%q", s), "%x": fmt.Sprintf("%x", s), "%d": fmt.Sprintf("%d", s),
		"record %v": fmt.Sprintf("%v", r), "record %+v": fmt.Sprintf("%+v", r), "record %#v": fmt.Sprintf("%#v", r), "pointer": fmt.Sprintf("%+v", &r),
		"error wrap": fmt.Errorf("x: %v", r).Error(),
	} {
		if strings.Contains(got, credA) || strings.Contains(got, "AAAAAAAA") {
			t.Errorf("%s printed the credential: %s", name, got)
		}
	}
	b, err := json.Marshal(map[string]any{"s": s, "r": r})
	if err != nil || strings.Contains(string(b), "AAAAAAAA") {
		t.Errorf("json: %s %v", b, err)
	}
	if s.Reveal() != credA {
		t.Error("Reveal must give the value back")
	}
	if got := Redact("bearer "+credA+" refused", s); strings.Contains(got, "AAAAAAAA") {
		t.Errorf("Redact left it: %s", got)
	}
}

func TestStoreKeepsOneRecordPerSessionPrivately4537(t *testing.T) {
	st := newStore(t)
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(rec("s2", "w2", credB, false)); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Load(srv, "s1")
	if err != nil || !ok || got.Credential.Reveal() != credA || !got.Accepted || got.WorkerID != "w1" {
		t.Fatalf("s1: %+v %v %v", got, ok, err)
	}
	if other, _, _ := st.Load(srv, "s2"); other.Credential.Reveal() != credB || other.Accepted {
		t.Fatalf("s2 must keep its own value and flag: %+v", other)
	}
	if _, ok, _ := st.Load("https://other.example", "s1"); ok {
		t.Fatal("a record is per server")
	}
	if runtime.GOOS != "windows" {
		_ = filepath.Walk(st.Dir, func(p string, fi os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if fi.IsDir() && fi.Mode().Perm()&0o077 != 0 {
				t.Errorf("directory %s is %v, want owner-only", p, fi.Mode().Perm())
			}
			if !fi.IsDir() && fi.Mode().Perm() != 0o600 {
				t.Errorf("file %s is %v, want 0600", p, fi.Mode().Perm())
			}
			return nil
		})
	}
	// a re-issue replaces the stored value
	if err := st.Save(rec("s1", "w1", credB, true)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := st.Load(srv, "s1"); got.Credential.Reveal() != credB {
		t.Fatal("the replaced value must be the stored one")
	}
	if err := st.Delete(srv, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.Load(srv, "s1"); ok {
		t.Fatal("deleted")
	}
	if err := st.Delete(srv, "s1"); err != nil {
		t.Fatalf("deleting a missing record is success: %v", err)
	}
}

func TestStoreRefusesWhatIsNotACredentialOrAPrivatePlainFile4537(t *testing.T) {
	st := newStore(t)
	for _, bad := range []string{"", "hdr_wsc_", "a-persons-token", "hdr_wsc_has space", "hdr_wsc_two\nlines"} {
		if err := st.Save(rec("s1", "w1", bad, true)); err == nil {
			t.Errorf("saved %q", bad)
		}
	}
	for _, id := range []string{"", "../escape", "a/b", strings.Repeat("x", 200)} {
		if err := st.Save(rec(id, "w1", credA, true)); err == nil {
			t.Errorf("saved a session id %q", id)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	p, _ := st.path(srv, "s1")
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Load(srv, "s1"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("a world-readable record is unsafe, got %v", err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Load(srv, "s1"); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("a symlink is unsafe, got %v", err)
	}
	// Save over a symlink replaces it and does not write through it.
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "{}" {
		t.Fatalf("Save wrote through the symlink: %s", b)
	}
}

func TestAStoredFileThatIsNotThisSessionsIsRefused4537(t *testing.T) {
	st := newStore(t)
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	p1, _ := st.path(srv, "s1")
	p2, _ := st.path(srv, "s2")
	b, _ := os.ReadFile(p1)
	if err := os.WriteFile(p2, b, 0o600); err != nil { // a record copied under another session's name
		t.Fatal(err)
	}
	if _, ok, err := st.Load(srv, "s2"); ok || err == nil {
		t.Fatalf("a file under another session's name must be refused: %v %v", ok, err)
	}
}

func writeBytes(p, s string) error { return os.WriteFile(p, []byte(s), 0o600) }

// A file that is a regular 0600 file but holds no session credential is refused, never handed to the transport.
func TestLoadRefusesAnEmptyCredential4537(t *testing.T) {
	st := newStore(t)
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	p, err := st.path(srv, "s1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	b = []byte(strings.Replace(string(b), credA, "", 1))
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Load(srv, "s1"); err == nil {
		t.Error("an empty credential must be refused")
	}
}

func TestPruneRemovesOnlyOldRecords4537(t *testing.T) {
	st := newStore(t)
	for _, id := range []string{"old", "new"} {
		if err := st.Save(rec(id, "w", credA, true)); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := st.path(srv, "old")
	past := time.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(p, past, past); err != nil {
		t.Fatal(err)
	}
	st.Prune(srv, time.Now().Add(-PruneAge))
	if _, found, _ := st.Load(srv, "old"); found {
		t.Error("an old record must be pruned")
	}
	if _, found, _ := st.Load(srv, "new"); !found {
		t.Error("a new record must stay")
	}
}

func TestTouchKeepsAUsedRecordFromBeingPruned4537(t *testing.T) {
	st := newStore(t)
	if err := st.Save(rec("used", "w", credA, true)); err != nil {
		t.Fatal(err)
	}
	p, _ := st.path(srv, "used")
	past := time.Now().Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(p, past, past); err != nil {
		t.Fatal(err)
	}
	st.Touch(srv, "used")
	st.Prune(srv, time.Now().Add(-PruneAge))
	if _, found, _ := st.Load(srv, "used"); !found {
		t.Error("a record in use must survive the prune")
	}
}

func TestPruneAgeIsSixtyDays4537(t *testing.T) {
	st := newStore(t)
	for _, id := range []string{"d59", "d61"} {
		if err := st.Save(rec(id, "w", credA, true)); err != nil {
			t.Fatal(err)
		}
	}
	for id, days := range map[string]int{"d59": 59, "d61": 61} {
		p, _ := st.path(srv, id)
		at := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	st.Prune(srv, time.Now().Add(-PruneAge))
	if _, found, _ := st.Load(srv, "d59"); !found {
		t.Error("a record 59 days old must stay")
	}
	if _, found, _ := st.Load(srv, "d61"); found {
		t.Error("a record 61 days old must go")
	}
}

// Load refuses a record path that is not a regular file (a directory, a symlink) and a record file swapped for another file.
func TestLoadRefusesNonRegularRecords4537(t *testing.T) {
	st := newStore(t)
	if err := st.Save(rec("s1", "w1", credA, true)); err != nil {
		t.Fatal(err)
	}
	p, _ := st.path(srv, "s1")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Load(srv, "s1"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("a directory at the record path must be refused as unsafe, got %v", err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(other, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, p); err != nil {
		t.Skip("no symlinks here")
	}
	if _, _, err := st.Load(srv, "s1"); !errors.Is(err, ErrUnsafe) {
		t.Errorf("a symlink at the record path must be refused as unsafe, got %v", err)
	}
}
