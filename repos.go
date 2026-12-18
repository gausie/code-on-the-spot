package main

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// spot dash lists the sessions of every repository it knows: the checkouts
// spot started or attached a session in, those in the config's repos, and
// the current one.

func reposDir(dir string) string { return filepath.Join(dir, "repos") }

// rememberRepo records the checkout under the repository's name, so the
// latest checkout used wins.
func (a *App) rememberRepo(r repo) {
	if err := os.MkdirAll(reposDir(a.dir), 0o700); err != nil {
		logger.Warn("remember repo", "err", err)
		return
	}
	if err := writePrivate(filepath.Join(reposDir(a.dir), r.name), []byte(r.root+"\n")); err != nil {
		logger.Warn("remember repo", "err", err)
	}
}

// knownRepos returns the current checkout (when withCurrent), the configured
// ones and the remembered ones, one per repository name with the first of
// them winning, sorted by name. Paths that no longer exist are skipped.
func knownRepos(dir string, configured []string, withCurrent bool) []repo {
	var paths []string
	if withCurrent {
		if wd, err := os.Getwd(); err == nil {
			paths = append(paths, wd)
		}
	}
	home, _ := os.UserHomeDir()
	for _, p := range configured {
		if p == "~" || strings.HasPrefix(p, "~/") {
			if home == "" {
				continue
			}
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
		paths = append(paths, p)
	}
	entries, _ := os.ReadDir(reposDir(dir))
	for _, e := range entries {
		if data, err := os.ReadFile(filepath.Join(reposDir(dir), e.Name())); err == nil {
			paths = append(paths, strings.TrimSpace(string(data)))
		}
	}
	var repos []repo
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			continue
		}
		r, err := repoAt(p)
		if err != nil || slices.ContainsFunc(repos, func(o repo) bool { return o.name == r.name }) {
			continue
		}
		repos = append(repos, r)
	}
	slices.SortFunc(repos, func(x, y repo) int { return cmp.Compare(x.name, y.name) })
	return repos
}
