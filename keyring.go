package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Off the Mac, spot keeps what the Keychain holds on the Mac in files:
// <base>/<service>/<account>, directories mode 700 and files mode 600, so
// only the user can read them.

var validKeyringName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func keyringPath(base, service, account string) (string, error) {
	for _, s := range []string{service, account} {
		// Names become path components; nothing may leave base.
		if !validKeyringName.MatchString(s) || strings.Contains(s, "..") {
			return "", fmt.Errorf("invalid key store name %q", s)
		}
	}
	return filepath.Join(base, service, account), nil
}

func keyringLoad(base, service, account string) ([]byte, error) {
	p, err := keyringPath(base, service, account)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNotInKeychain
	}
	return data, err
}

func keyringSave(base, service, account string, data []byte) error {
	p, err := keyringPath(base, service, account)
	if err != nil {
		return err
	}
	for _, dir := range []string{base, filepath.Dir(p)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		// MkdirAll keeps the mode of a directory that exists.
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return writePrivate(p, data)
}
