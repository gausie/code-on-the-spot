package main

import (
	"errors"

	"github.com/keybase/go-keychain"
)

// The service account key lives in the login Keychain as a generic password
// of this service, with the project id as its account. spot creates the
// item, so macOS lets only the spot binary read it without asking.
const keychainService = "code-on-the-spot"

func loadKey(project string) ([]byte, error) {
	key, err := keychain.GetGenericPassword(keychainService, project, "", "")
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, errNoKey
	}
	return key, nil
}

// saveKey replaces the key in place, so a failure leaves the old one.
func saveKey(project string, key []byte) error {
	query := keychain.NewItem()
	query.SetSecClass(keychain.SecClassGenericPassword)
	query.SetService(keychainService)
	query.SetAccount(project)
	update := keychain.NewItem()
	update.SetData(key)
	err := keychain.UpdateItem(query, update)
	if !errors.Is(err, keychain.ErrorItemNotFound) {
		return err
	}
	return keychain.AddItem(keychain.NewGenericPassword(keychainService, project, "spot service account key ("+project+")", key, ""))
}
