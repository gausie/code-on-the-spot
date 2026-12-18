package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// repo is the local checkout spot was started in.
type repo struct {
	root string // top level of the current worktree
	// name of the main checkout plus a hash of its origin (or path), shared
	// by its worktrees; two clones that share a directory name stay apart.
	name string
}

func (r repo) mirror() string { return "/data/git/" + r.name + ".git" }

func (r repo) work(name string) string { return "/data/work/" + r.name + "/" + name }

// short is the repository's name without its hash.
func (r repo) short() string {
	if i := strings.LastIndexByte(r.name, '-'); i > 0 {
		return r.name[:i]
	}
	return r.name
}

func currentRepo() (repo, error) { return repoAt("") }

// repoAt is the checkout in dir, or in the working directory for "".
func repoAt(dir string) (repo, error) {
	root, err := gitOut(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return repo{}, fmt.Errorf("not in a git repository: %w", err)
	}
	common, err := gitOut(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return repo{}, err
	}
	main := common
	if filepath.Base(common) == ".git" {
		main = filepath.Dir(common)
	}
	id := main
	if origin, err := gitOut(root, "remote", "get-url", "origin"); err == nil {
		id = canonicalOrigin(root, origin)
	}
	sum := sha256.Sum256([]byte(id))
	// Only characters that tmux names, shell scripts and tr on the VM keep as they are.
	base := unsafeName.ReplaceAllString(strings.TrimSuffix(filepath.Base(main), ".git"), "_")
	return repo{root: root, name: base + "-" + hex.EncodeToString(sum[:3])}, nil
}

// canonicalOrigin identifies the repository behind an origin URL: GitHub
// URLs by owner and name in any of their spellings, local paths by their
// absolute path.
func canonicalOrigin(root, origin string) string {
	o := strings.TrimSuffix(githubHTTPS(origin), ".git")
	if strings.HasPrefix(o, "https://github.com/") {
		return strings.ToLower(o)
	}
	if !strings.Contains(o, "://") && !strings.Contains(o, ":") {
		if !filepath.IsAbs(o) {
			o = filepath.Join(root, o)
		}
		if abs, err := filepath.EvalSymlinks(o); err == nil {
			return abs
		}
	}
	return o
}

// githubHTTPS rewrites SSH GitHub URLs to HTTPS: the VM authenticates to
// GitHub with the forwarded token, which works only over HTTPS.
func githubHTTPS(origin string) string {
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "ssh://git@github.com:22/", "ssh://git@ssh.github.com:443/"} {
		if rest, ok := strings.CutPrefix(origin, prefix); ok {
			return "https://github.com/" + rest
		}
	}
	return origin
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// gitToVM runs a local git command whose remote is the VM mirror. Hooks are
// skipped: a pre-push hook would run the checks on the Mac.
func (a *App) gitToVM(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND=ssh -F "+shellQuote(a.sshConfig))
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (a *App) mirrorURL(r repo) string { return sshHost + ":" + r.mirror() }

// ensureMirror creates the bare mirror of the repository on the VM and
// refreshes origin/main. A GitHub repository is cloned on the VM, which is
// faster than uploading its history from the Mac.
func (a *App) ensureMirror(r repo) error {
	origin, _ := gitOut(r.root, "remote", "get-url", "origin")
	origin = githubHTTPS(origin)
	// The URL is stored in the VM's mirror; a token in it would end up there.
	if u, err := url.Parse(origin); err == nil && u.User != nil && (u.Scheme != "ssh" || hasPassword(u)) {
		return fmt.Errorf("the origin URL of %s://%s carries credentials; use a credential helper instead", u.Scheme, u.Host)
	}
	// A repository-relative hooks path works on the VM; an absolute one is a Mac path.
	hooks, _ := gitOut(r.root, "config", "--get", "core.hooksPath")
	if filepath.IsAbs(hooks) || strings.HasPrefix(hooks, "~") {
		hooks = ""
	}
	m := shellQuote(r.mirror())
	script := fmt.Sprintf(`set -e
m=%s; origin=%s
if [ ! -d "$m" ]; then
  if [ -n "$origin" ] && case "$origin" in https://github.com/*) true;; *) false;; esac; then
    echo "cloning $origin on the VM" >&2
    if git clone -q --bare "$origin" "$m"; then cloned=1
    else echo "spot: the VM cannot clone $origin; uploading from this Mac" >&2; rm -rf "$m"; git init -q --bare "$m"; fi
  else
    git init -q --bare "$m"
  fi
  [ -n "$origin" ] && { git -C "$m" remote get-url origin >/dev/null 2>&1 || git -C "$m" remote add origin "$origin"; }
  git -C "$m" config remote.origin.fetch '+refs/heads/*:refs/remotes/origin/*'
  [ -n "${cloned:-}" ] && echo cloned || echo new
fi
[ -n %s ] && git -C "$m" config core.hooksPath %s
if [ -n "$origin" ]; then git -C "$m" fetch -q origin || echo "spot: fetching origin on the VM failed; origin/* may be stale" >&2; fi
`, m, shellQuote(origin), shellQuote(hooks), shellQuote(hooks))
	out, err := a.remote(script)
	if err != nil {
		return fmt.Errorf("mirror: %w", err)
	}
	// A repository without commits has no history yet; spot run sends its
	// snapshot on its own.
	if _, err := gitOut(r.root, "rev-parse", "-q", "--verify", "HEAD"); strings.TrimSpace(out) == "new" && err == nil {
		a.say("uploading %s history to the VM (once)", r.name)
		return a.gitToVM(r.root, "push", "-q", "--no-verify", a.mirrorURL(r), "HEAD:refs/heads/spot/base")
	}
	return nil
}

// copyIncludes streams a tar of the git-ignored files listed in
// .worktreeinclude (such as .env) into the remote shell command, and
// reports whether there were any.
func (a *App) copyIncludes(r repo, remote string) (bool, error) {
	if _, err := os.Stat(filepath.Join(r.root, ".worktreeinclude")); err != nil {
		return false, nil
	}
	// Raw output: the NUL-separated names must reach tar untouched.
	ls := exec.Command("git", "ls-files", "--others", "--ignored", "--exclude-from=.worktreeinclude", "-z")
	ls.Dir = r.root
	listBytes, err := ls.Output()
	if err != nil {
		return false, fmt.Errorf("list .worktreeinclude files: %w", err)
	}
	list := string(listBytes)
	if list == "" {
		return false, nil
	}
	tar := exec.Command("tar", append(append([]string{"-c"}, tarNoMetadata()...), "--null", "-T", "-")...)
	tar.Dir = r.root
	// No AppleDouble ._ files for extended attributes: they would show up as
	// untracked files in the worktree.
	tar.Env = append(os.Environ(), "COPYFILE_DISABLE=1")
	tar.Stdin = strings.NewReader(list)
	ssh := a.ssh(nil, remote)
	pipe, err := tar.StdoutPipe()
	if err != nil {
		return false, err
	}
	ssh.Stdin = pipe
	ssh.Stderr = os.Stderr
	if err := tar.Start(); err != nil {
		return false, err
	}
	if err := ssh.Run(); err != nil {
		_ = tar.Process.Kill()
		_ = tar.Wait()
		return false, fmt.Errorf("copy .worktreeinclude files: %w", err)
	}
	return true, tar.Wait()
}

func hasPassword(u *url.URL) bool {
	_, ok := u.User.Password()
	return ok
}
