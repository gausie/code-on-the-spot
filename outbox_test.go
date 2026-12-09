package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOutboxName(t *testing.T) {
	for name, want := range map[string]bool{
		"report.zip": true, "a b (1).txt": true,
		"": false, ".report.zip.123": false, "..": false, "a/b": false,
	} {
		assert.Equal(t, want, outboxName(name), name)
	}
}

func TestFreePath(t *testing.T) {
	dir := t.TempDir()
	assert.Equal(t, filepath.Join(dir, "r.zip"), freePath(dir, "r.zip"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r.zip"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "r (2).zip"), nil, 0o600))
	assert.Equal(t, filepath.Join(dir, "r (3).zip"), freePath(dir, "r.zip"))
}
