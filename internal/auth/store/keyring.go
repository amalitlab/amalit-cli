package store

import (
	"errors"

	"github.com/zalando/go-keyring"
)

const keyringService = "amalit-cli"

// legacyKeyringService is the service hadron stored tokens under before v2.0.0
// renamed the CLI to amalit (hadron-cli#4130). A keychain cannot list a
// service's accounts, so its tokens are moved one at a time, when first asked
// for: see Keyring.Get.
const legacyKeyringService = "hadron-cli"

// Keyring stores tokens in the OS keychain (macOS Keychain,
// libsecret, Windows Credential Manager).
type Keyring struct{}

func (Keyring) Name() string { return "keychain" }

// Get reads the token under amalit's service. When there is none, a token
// hadron stored for the same host is copied over and returned, so a user
// signed in with hadron stays signed in; hadron's copy is left in place.
func (Keyring) Get(host string) (string, error) {
	return getWithLegacy(keyringBackend{}, host)
}

func (Keyring) Set(host, token string) error {
	return keyring.Set(keyringService, host, token)
}

// Delete removes the host's token under both services: a token left under
// hadron's would otherwise come back through Get, undoing a logout.
func (Keyring) Delete(host string) error {
	return deleteWithLegacy(keyringBackend{}, host)
}

// backend is the keychain as these functions use it, so tests need no real
// keychain.
type backend interface {
	get(service, host string) (string, error)
	set(service, host, token string) error
	del(service, host string) error
}

type keyringBackend struct{}

func (keyringBackend) get(service, host string) (string, error) {
	t, err := keyring.Get(service, host)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return t, err
}

func (keyringBackend) set(service, host, token string) error {
	return keyring.Set(service, host, token)
}

func (keyringBackend) del(service, host string) error {
	err := keyring.Delete(service, host)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func getWithLegacy(b backend, host string) (string, error) {
	token, err := b.get(keyringService, host)
	if !errors.Is(err, ErrNotFound) {
		return token, err
	}
	old, oerr := b.get(legacyKeyringService, host)
	if errors.Is(oerr, ErrNotFound) {
		return "", ErrNotFound // nothing under hadron's service either
	}
	if oerr != nil {
		// hadron's entry cannot be read: say so rather than answer "not
		// signed in" over a token that may be there (#125).
		return "", oerr
	}
	// Best effort: an unwritable keychain still returns the token, and the
	// next Get copies it again.
	_ = b.set(keyringService, host, old)
	return old, nil
}

func deleteWithLegacy(b backend, host string) error {
	err := b.del(keyringService, host)
	oerr := b.del(legacyKeyringService, host)
	switch {
	case err == nil || errors.Is(err, ErrNotFound) && oerr == nil:
		if oerr != nil && !errors.Is(oerr, ErrNotFound) {
			return oerr
		}
		return nil
	case errors.Is(err, ErrNotFound) && errors.Is(oerr, ErrNotFound):
		return ErrNotFound
	case errors.Is(err, ErrNotFound):
		return oerr
	default:
		return err
	}
}
