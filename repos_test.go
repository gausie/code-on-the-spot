package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func gitRepo(t *testing.T, dir, origin string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	abs, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	return abs
}

func TestKnownRepos(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "spot")
	cosmo := gitRepo(t, filepath.Join(home, "src", "cosmo"), "git@github.com:wundergraph/cosmo.git")
	// The same repository in a second checkout: one entry, the first seen.
	cosmo2 := gitRepo(t, filepath.Join(home, "other", "cosmo"), "https://github.com/wundergraph/cosmo")
	gc := gitRepo(t, filepath.Join(home, "src", "ground-control"), "https://github.com/x/ground-control")
	spotRepo := gitRepo(t, filepath.Join(home, "spot"), "https://github.com/x/spot")

	a := &App{dir: dir}
	r, err := repoAt(gc)
	require.NoError(t, err)
	a.rememberRepo(r)
	r2, err := repoAt(cosmo2)
	require.NoError(t, err)
	a.rememberRepo(r2)
	// A remembered checkout that was deleted since.
	a.rememberRepo(repo{name: "gone-000000", root: filepath.Join(home, "gone")})

	configured := []string{"~/src/cosmo", "~/src/cosmo", filepath.Join(home, "missing"), "relative/path"}
	names := func(rs []repo) (out [][2]string) {
		for _, r := range rs {
			out = append(out, [2]string{r.name, r.root})
		}
		return out
	}
	cosmoName := "cosmo-" + r2.name[len(r2.name)-6:]
	assert.Equal(t, [][2]string{{cosmoName, cosmo}, {r.name, gc}}, names(knownRepos(dir, configured, false)))

	// The current checkout counts, from any directory in it.
	sub := filepath.Join(spotRepo, "sub")
	require.NoError(t, os.MkdirAll(sub, 0o755))
	t.Chdir(sub)
	got := knownRepos(dir, nil, true)
	assert.Len(t, got, 3)
	assert.Equal(t, [2]string{"cosmo-" + r2.name[len(r2.name)-6:], cosmo2}, names(got)[0])
	assert.Equal(t, spotRepo, got[2].root)
	assert.Equal(t, "spot", got[2].short())
}
