//go:build !darwin

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// spot auth and spot secret go through the file key store off the Mac.
func TestKeyStoreOffTheMac(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	_, err := loadKey("p1")
	assert.ErrorIs(t, err, errNoKey)
	require.NoError(t, saveKey("p1", []byte(`{"type":"service_account"}`)))
	key, err := loadKey("p1")
	require.NoError(t, err)
	assert.Equal(t, `{"type":"service_account"}`, string(key))

	secrets, err := loadSecrets(globalScope)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{}, secrets)
	require.NoError(t, saveSecrets(globalScope, map[string]string{"OPENAI_API_KEY": "sk-1"}))
	secrets, err = loadSecrets(globalScope)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"OPENAI_API_KEY": "sk-1"}, secrets)

	fi, err := os.Stat(filepath.Join(home, ".config", "spot", "keyring", "code-on-the-spot-secrets", "global"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode())
}
