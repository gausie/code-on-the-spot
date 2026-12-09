package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasteFilter(t *testing.T) {
	var out bytes.Buffer
	f := &pasteFilter{out: &out, rewrite: func(s string) string { return "<" + s + ">" }}

	// Typing passes through; a paste split across reads is rewritten whole.
	f.write([]byte("ab\x1b[A"))
	f.write([]byte("c\x1b[20"))
	assert.True(t, f.pending())
	f.write([]byte("0~/Users/x/my\\ fi"))
	f.write([]byte("le.zip \x1b[201~d"))
	assert.False(t, f.pending())
	assert.Equal(t, "ab\x1b[Ac\x1b[200~</Users/x/my\\ file.zip >\x1b[201~d", out.String())

	// A lone Escape is held until flushed.
	out.Reset()
	f.write([]byte("\x1b"))
	assert.Equal(t, "", out.String())
	f.flush()
	assert.Equal(t, "\x1b", out.String())

	// A paste without its end goes through unchanged on flush.
	out.Reset()
	f.write([]byte("\x1b[200~abc"))
	f.flush()
	assert.Equal(t, "\x1b[200~abc", out.String())
}

func TestShellWords(t *testing.T) {
	w, ok := shellWords(`/a/my\ file.zip '/b/it is' "/c/x y" plain`)
	assert.True(t, ok)
	assert.Equal(t, []string{"/a/my file.zip", "/b/it is", "/c/x y", "plain"}, w)
	_, ok = shellWords(`'/open`)
	assert.False(t, ok)
}

func TestEscapePath(t *testing.T) {
	assert.Equal(t, `/data/u/ab12/my\ file\ \(1\).zip`, escapePath("/data/u/ab12/my file (1).zip"))
	assert.Equal(t, "/data/u/Bild-ä.png", escapePath("/data/u/Bild-ä.png"))
}

func TestDroppedPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "my file.zip")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o600))

	paths, ok := droppedPaths(escapePath(file) + " " + escapePath(dir) + " ")
	assert.True(t, ok)
	assert.Equal(t, []string{file, dir}, paths)

	// Text that is not only existing absolute paths stays a plain paste.
	_, ok = droppedPaths("fix " + escapePath(file))
	assert.False(t, ok)
	_, ok = droppedPaths(escapePath(filepath.Join(dir, "missing.zip")))
	assert.False(t, ok)
	_, ok = droppedPaths("")
	assert.False(t, ok)
}
