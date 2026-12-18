//go:build !darwin

package main

import "path/filepath"

// Off the Mac the service account key and the secrets live in files
// (keyring.go).
const keyStore = "key store (~/.config/spot/keyring)"

func keyringBase() (string, error) {
	dir, err := configDir()
	return filepath.Join(dir, "keyring"), err
}

func keychainLoad(service, account string) ([]byte, error) {
	base, err := keyringBase()
	if err != nil {
		return nil, err
	}
	return keyringLoad(base, service, account)
}

// keychainSave stores data; the label only names Keychain items on the Mac.
func keychainSave(service, account, _ string, data []byte) error {
	base, err := keyringBase()
	if err != nil {
		return err
	}
	return keyringSave(base, service, account, data)
}
