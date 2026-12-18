package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyringRoundTrip(t *testing.T) {
	base := filepath.Join(t.TempDir(), "keyring")
	_, err := keyringLoad(base, "code-on-the-spot", "p1")
	assert.ErrorIs(t, err, errNotInKeychain)

	require.NoError(t, keyringSave(base, "code-on-the-spot", "p1", []byte(`{"k":1}`)))
	require.NoError(t, keyringSave(base, "code-on-the-spot", "p1", []byte(`{"k":2}`)))
	got, err := keyringLoad(base, "code-on-the-spot", "p1")
	require.NoError(t, err)
	assert.Equal(t, `{"k":2}`, string(got))

	for p, want := range map[string]os.FileMode{
		base:                                    0o700 | os.ModeDir,
		filepath.Join(base, "code-on-the-spot"): 0o700 | os.ModeDir,
		filepath.Join(base, "code-on-the-spot", "p1"): 0o600,
	} {
		fi, err := os.Stat(p)
		require.NoError(t, err)
		assert.Equal(t, want, fi.Mode(), p)
	}
	// No temporary files are left behind.
	entries, err := os.ReadDir(filepath.Join(base, "code-on-the-spot"))
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	// A directory made earlier with a wider mode is narrowed.
	require.NoError(t, os.Chmod(base, 0o755))
	require.NoError(t, keyringSave(base, "code-on-the-spot-secrets", "global", []byte(`{}`)))
	fi, err := os.Stat(base)
	require.NoError(t, err)
	assert.Equal(t, 0o700|os.ModeDir, fi.Mode())
}

func TestKeyringRejectsBadNames(t *testing.T) {
	base := t.TempDir()
	for _, n := range []string{"", ".", "..", "../x", "a/b", `a\b`, "a..b", ".hidden", "a\x00b"} {
		_, err := keyringLoad(base, "code-on-the-spot", n)
		assert.EqualError(t, err, fmt.Sprintf("invalid key store name %q", n), n)
		assert.EqualError(t, keyringSave(base, n, "global", nil), fmt.Sprintf("invalid key store name %q", n), n)
	}
	entries, err := os.ReadDir(base)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
