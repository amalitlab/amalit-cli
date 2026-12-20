package store

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/amalitlab/amalit-cli/v2/internal/config"
)

// File stores tokens in ~/.config/amalit/auth.json with 0600 perms.
type File struct{}

type authFile struct {
	Hosts map[string]hostAuth `json:"hosts"`
}

type hostAuth struct {
	Token string `json:"token"`
}

func (File) Name() string { return "file" }

func (File) Get(host string) (string, error) {
	data, err := readAuthFile()
	if err != nil {
		return "", err
	}
	entry, ok := data.Hosts[host]
	if !ok || entry.Token == "" {
		return "", ErrNotFound
	}
	return entry.Token, nil
}

func (File) Set(host, token string) error {
	// Lock the whole read-modify-write so two concurrent logins can't each read
	// the file before the other writes and silently drop one host's token (#118).
	return config.WithLock(func() error {
		data, err := readAuthFile()
		if err != nil {
			return err
		}
		data.Hosts[host] = hostAuth{Token: token}
		return writeAuthFile(data)
	})
}

// Delete removes the host's token from amalit's auth.json and from the
// auth.json hadron kept before v2.0.0: a copy left there would keep a logged-out
// credential on disk, as the keychain delete avoids by clearing both services
// (#4130).
func (File) Delete(host string) error {
	return config.WithLock(func() error {
		removed := false
		data, err := readAuthFile()
		if err != nil {
			return err
		}
		if _, ok := data.Hosts[host]; ok {
			delete(data.Hosts, host)
			if err := writeAuthFile(data); err != nil {
				return err
			}
			removed = true
		}
		legacyRemoved, err := deleteLegacyAuthFileHost(host)
		if err != nil {
			return err
		}
		if !removed && !legacyRemoved {
			return ErrNotFound
		}
		return nil
	})
}

// deleteLegacyAuthFileHost removes host from hadron's auth.json, if it has one
// with that host. No such file or host is not an error; a file that cannot be
// read or rewritten is, because the token would stay on disk.
func deleteLegacyAuthFileHost(host string) (bool, error) {
	dir, err := config.LegacyDir()
	if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "auth.json")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	data := &authFile{}
	if err := json.Unmarshal(raw, data); err != nil {
		return false, err
	}
	if _, ok := data.Hosts[host]; !ok {
		return false, nil
	}
	delete(data.Hosts, host)
	if data.Hosts == nil {
		data.Hosts = map[string]hostAuth{}
	}
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return false, err
	}
	if err := config.WriteFileAtomic(path, append(out, '\n'), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func readAuthFile() (*authFile, error) {
	data := &authFile{Hosts: map[string]hostAuth{}}
	path, err := config.AuthFile()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return data, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, data); err != nil {
		return nil, err
	}
	if data.Hosts == nil {
		data.Hosts = map[string]hostAuth{}
	}
	return data, nil
}

func writeAuthFile(data *authFile) error {
	if _, err := config.EnsureDir(); err != nil {
		return err
	}
	path, err := config.AuthFile()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(path, append(raw, '\n'), 0o600)
}
