//go:build !darwin

package main

import "errors"

// spot runs on macOS; this lets the package build and test elsewhere,
// such as on the VM through spot run.

func loadKey(string) ([]byte, error) {
	return nil, errors.New("the service account key lives in the macOS Keychain")
}

func saveKey(string, []byte) error {
	return errors.New("the service account key lives in the macOS Keychain")
}

func keychainLoad(string, string) ([]byte, error) {
	return nil, errors.New("secrets live in the macOS Keychain")
}

func keychainSave(string, string, string, []byte) error {
	return errors.New("secrets live in the macOS Keychain")
}
