package store

import (
	"errors"
	"github.com/amalitlab/amalit-cli/v2/internal/config"
	"github.com/gofrs/flock"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// lockedKeychain4143 is a keychain that runs a hook when hadron's entry is
// read: the moment between the read-through's read and its write, where a
// login or a logout in another process can land.
type lockedKeychain4143 struct {
	mu           sync.Mutex
	items        map[string]string
	onLegacyRead func()
}

func (k *lockedKeychain4143) get(service, host string) (string, error) {
	if service == legacyKeyringService && k.onLegacyRead != nil {
		k.onLegacyRead()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	t, ok := k.items[service+"\x00"+host]
	if !ok {
		return "", ErrNotFound
	}
	return t, nil
}

func (k *lockedKeychain4143) set(service, host, token string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.items[service+"\x00"+host] = token
	return nil
}

func (k *lockedKeychain4143) del(service, host string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := service + "\x00" + host
	if _, ok := k.items[key]; !ok {
		return ErrNotFound
	}
	delete(k.items, key)
	return nil
}

func (k *lockedKeychain4143) item(service, host string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.items[service+"\x00"+host]
	return v, ok
}

// concurrently runs op in another goroutine as the read-through reads hadron's
// entry, and gives it a moment to finish there: an op that does not take the
// lock the read-through holds finishes inside the window; one that does waits
// for the read-through to end. The returned func waits for it.
func concurrently4143(k *lockedKeychain4143, op func()) (wait func()) {
	done := make(chan struct{})
	k.onLegacyRead = func() {
		k.onLegacyRead = nil
		go func() { op(); close(done) }()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
		}
	}
	return func() { <-done }
}

// #4143 item 2 (security F5): a login that lands between the read-through's
// read of hadron's entry and its write of amalit's keeps its newer token.
func TestKeyringReadThroughKeepsALoginThatLandsInBetween4143(t *testing.T) {
	setupConfigDir(t)
	k := &lockedKeychain4143{items: map[string]string{legacyKeyringService + "\x00h": "old"}}
	wait := concurrently4143(k, func() {
		if err := setWithLock(k, "h", "new"); err != nil {
			t.Error(err)
		}
	})
	if _, err := getWithLegacy(k, "h"); err != nil {
		t.Fatal(err)
	}
	wait()
	if got, _ := k.item(keyringService, "h"); got != "new" {
		t.Fatalf("amalit's entry = %q, want the login's newer token", got)
	}
}

// A logout in between is not undone: the read-through must not bring hadron's
// token back after the logout removed it.
func TestKeyringReadThroughDoesNotUndoALogout4143(t *testing.T) {
	setupConfigDir(t)
	k := &lockedKeychain4143{items: map[string]string{legacyKeyringService + "\x00h": "old"}}
	wait := concurrently4143(k, func() {
		if err := deleteWithLegacy(k, "h"); err != nil && !errors.Is(err, ErrNotFound) {
			t.Error(err)
		}
	})
	if _, err := getWithLegacy(k, "h"); err != nil {
		t.Fatal(err)
	}
	wait()
	if v, ok := k.item(keyringService, "h"); ok {
		t.Fatalf("amalit's entry %q is back after the logout", v)
	}
	if v, ok := k.item(legacyKeyringService, "h"); ok {
		t.Fatalf("hadron's entry %q is still there after the logout", v)
	}
}

// #4158 (SECURITY F2, BLIND F1): the keyring read-through, which takes the real
// config lock, returns its timeout unchanged and wrapping ErrLockTimeout, so a
// caller can tell it from "not signed in".
func TestKeyringReadThroughReturnsTheLockTimeout4158(t *testing.T) {
	setupConfigDir(t)
	dir, err := config.EnsureDir()
	if err != nil {
		t.Fatal(err)
	}
	held := flock.New(filepath.Join(dir, ".lock"))
	if err := held.Lock(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Unlock() }()
	prev := config.LockWait
	config.LockWait = 100 * time.Millisecond
	defer func() { config.LockWait = prev }()

	k := &lockedKeychain4143{items: map[string]string{}} // nothing under either service: the read-through takes the lock
	if _, err := getWithLegacy(k, "h"); !errors.Is(err, config.ErrLockTimeout) {
		t.Fatalf("err = %v; want the lock timeout", err)
	}
}
