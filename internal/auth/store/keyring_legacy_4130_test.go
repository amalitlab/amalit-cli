package store

import (
	"errors"
	"testing"
)

type fakeKeychain4130 struct {
	items map[string]string // service + "\x00" + host
	fail  map[string]error  // per service, for every op
}

func (k *fakeKeychain4130) get(service, host string) (string, error) {
	if err := k.fail[service]; err != nil {
		return "", err
	}
	t, ok := k.items[service+"\x00"+host]
	if !ok {
		return "", ErrNotFound
	}
	return t, nil
}

func (k *fakeKeychain4130) set(service, host, token string) error {
	if err := k.fail[service]; err != nil {
		return err
	}
	k.items[service+"\x00"+host] = token
	return nil
}

func (k *fakeKeychain4130) del(service, host string) error {
	if err := k.fail[service]; err != nil {
		return err
	}
	key := service + "\x00" + host
	if _, ok := k.items[key]; !ok {
		return ErrNotFound
	}
	delete(k.items, key)
	return nil
}

// #4130: a token hadron stored is read, copied to amalit's service and left in
// hadron's; amalit's own token wins.
func TestKeyringReadsHadronsTokenOnce4130(t *testing.T) {
	k := &fakeKeychain4130{items: map[string]string{legacyKeyringService + "\x00h": "old"}}
	if got, err := getWithLegacy(k, "h"); err != nil || got != "old" {
		t.Fatalf("got %q, %v", got, err)
	}
	if k.items[keyringService+"\x00h"] != "old" || k.items[legacyKeyringService+"\x00h"] != "old" {
		t.Fatalf("items %v: want the token copied, hadron's kept", k.items)
	}
	k.items[keyringService+"\x00h"] = "new"
	if got, _ := getWithLegacy(k, "h"); got != "new" {
		t.Fatalf("got %q, want amalit's own token", got)
	}
	if _, err := getWithLegacy(k, "other"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound for a host neither stored, got %v", err)
	}
	// hadron's entry cannot be read: the error, not "not signed in".
	boom := errors.New("locked")
	k.fail = map[string]error{legacyKeyringService: boom}
	if _, err := getWithLegacy(k, "other"); !errors.Is(err, boom) {
		t.Fatalf("got %v, want hadron's read error", err)
	}
}

// A logout must remove hadron's copy too, or the next read brings it back.
func TestKeyringDeleteRemovesBoth4130(t *testing.T) {
	k := &fakeKeychain4130{items: map[string]string{legacyKeyringService + "\x00h": "old", keyringService + "\x00h": "new"}}
	if err := deleteWithLegacy(k, "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := getWithLegacy(k, "h"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete, got %v; want ErrNotFound", err)
	}
	k.items[legacyKeyringService+"\x00g"] = "old"
	if err := deleteWithLegacy(k, "g"); err != nil {
		t.Fatalf("hadron's token alone: %v", err)
	}
	if err := deleteWithLegacy(k, "none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing stored: %v; want ErrNotFound", err)
	}
	boom := errors.New("locked")
	k.items[keyringService+"\x00x"] = "new"
	k.items[legacyKeyringService+"\x00x"] = "old"
	k.fail = map[string]error{legacyKeyringService: boom}
	if err := deleteWithLegacy(k, "x"); !errors.Is(err, boom) {
		t.Fatalf("hadron's delete failed: got %v; a token left there would come back", err)
	}
}
