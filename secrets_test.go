package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvFile(t *testing.T) {
	got := envFile(map[string]string{"GEMINI_API_KEY": "g'1 $x", "A": "line1\nline2"})
	assert.Equal(t, "# spot secrets: A GEMINI_API_KEY\nexport A='line1\nline2'\nexport GEMINI_API_KEY='g'\\''1 $x'\n", got)
	assert.Equal(t, "", envFile(map[string]string{}))

	// bash reads back exactly the values.
	f := filepath.Join(t.TempDir(), "env")
	require.NoError(t, os.WriteFile(f, []byte(got), 0o600))
	out, err := exec.Command("bash", "-c", `. "$1"; printf '%s|%s' "$A" "$GEMINI_API_KEY"`, "bash", f).Output()
	require.NoError(t, err)
	assert.Equal(t, "line1\nline2|g'1 $x", string(out))
}

func TestValidEnvName(t *testing.T) {
	for name, want := range map[string]bool{
		"TYPESAFE_AI_API_KEY": true, "_x1": true, "1A": false, "A-B": false, "": false, "A B": false, "A;rm": false,
	} {
		assert.Equal(t, want, validEnvName.MatchString(name), name)
	}
}

func TestReadSecretFromPipe(t *testing.T) {
	read := func(in string) (string, error) {
		f := filepath.Join(t.TempDir(), "in")
		require.NoError(t, os.WriteFile(f, []byte(in), 0o600))
		fh, err := os.Open(f)
		require.NoError(t, err)
		defer fh.Close()
		return readSecret(fh, "KEY")
	}
	v, err := read("sk-123\n")
	require.NoError(t, err)
	assert.Equal(t, "sk-123", v)
	_, err = read("\n")
	assert.Equal(t, "empty value for KEY", err.Error())
}
