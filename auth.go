package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// spot acts as this service account; README, Google Cloud setup.
const serviceAccountName = "spot-cli"

const cloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

var errNoKey = errors.New("no service account key in the Keychain; set one up with spot auth (see the README)")

// keyTokenSource mints access tokens from the service account key in the
// Keychain. Tokens and their expiry are cached per project in a mode 600
// file for up to an hour, so most spot commands and every SSH connection
// skip the Keychain.
type keyTokenSource struct {
	ctx            context.Context
	project, cache string
	minLife        time.Duration // a cached token with less left is replaced
}

type cachedToken struct {
	AccessToken string    `json:"access_token"`
	Expiry      time.Time `json:"token_expiry"`
}

func (k keyTokenSource) Token() (*oauth2.Token, error) {
	var tok cachedToken
	if data, err := os.ReadFile(k.cache); err == nil && json.Unmarshal(data, &tok) == nil && time.Until(tok.Expiry) > k.minLife {
		return &oauth2.Token{AccessToken: tok.AccessToken, Expiry: tok.Expiry}, nil
	}
	key, err := loadKey(k.project)
	if err != nil {
		return nil, err
	}
	creds, err := google.CredentialsFromJSONWithType(k.ctx, key, google.ServiceAccount, cloudPlatformScope)
	if err != nil {
		return nil, fmt.Errorf("service account key in the Keychain: %w", err)
	}
	t, err := creds.TokenSource.Token()
	if err != nil {
		return nil, err
	}
	// The cache only saves time; a token that cannot be cached still works.
	if data, err := json.Marshal(cachedToken{AccessToken: t.AccessToken, Expiry: t.Expiry}); err == nil {
		if err := writePrivate(k.cache, data); err != nil {
			fmt.Fprintln(os.Stderr, "spot: cache the access token:", err)
		}
	}
	return t, nil
}

func tokenCache(dir, project string) string {
	return filepath.Join(dir, "token-"+project+".json")
}

func newTokenSource(ctx context.Context, project, dir string) oauth2.TokenSource {
	return oauth2.ReuseTokenSource(nil, keyTokenSource{ctx: ctx, project: project, cache: tokenCache(dir, project), minLife: 5 * time.Minute})
}

// writePrivate replaces path with data, readable only by the user.
func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// storeKey reads the key (JSON) of the project's spot-cli service account
// from r, checks that it mints a token, and stores it in the login Keychain,
// replacing an earlier one.
func storeKey(ctx context.Context, cfg Config, dir string, r io.Reader) error {
	key, err := io.ReadAll(io.LimitReader(r, 64<<10))
	if err != nil {
		return err
	}
	var id struct {
		ProjectID   string `json:"project_id"`
		ClientEmail string `json:"client_email"`
	}
	if err := json.Unmarshal(key, &id); err != nil {
		return fmt.Errorf("not a service account key: %w", err)
	}
	// A key of another account would quietly give spot that account's rights.
	if want := serviceAccountName + "@" + cfg.Project + ".iam.gserviceaccount.com"; id.ClientEmail != want || id.ProjectID != cfg.Project {
		return fmt.Errorf("the key belongs to %s in project %s; spot needs a key of %s", id.ClientEmail, id.ProjectID, want)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	creds, err := google.CredentialsFromJSONWithType(ctx, key, google.ServiceAccount, cloudPlatformScope)
	if err != nil {
		return fmt.Errorf("not a service account key: %w", err)
	}
	// A new key takes a few seconds to be accepted.
	for start := time.Now(); ; {
		_, err := creds.TokenSource.Token()
		if err == nil {
			break
		}
		if time.Since(start) > time.Minute {
			return fmt.Errorf("the key does not work: %w", err)
		}
		if err := sleepCtx(ctx, 5*time.Second); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := saveKey(cfg.Project, key); err != nil {
		return fmt.Errorf("store the key in the Keychain: %w", err)
	}
	// A token from the previous key must not outlive it.
	if err := os.Remove(tokenCache(dir, cfg.Project)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Printf("stored the key of %s in the login Keychain\n", id.ClientEmail)
	return nil
}

// tunnel is the SSH ProxyCommand: it runs gcloud's IAP tunnel to the
// instance with a fresh access token of the service account. gcloud gets
// its own empty configuration, so neither a login nor an impersonation
// setting of the user's gcloud applies, and the token in a mode 600 file of
// its own, which is removed with the next tunnel after an hour.
//
// gcloud never refreshes a token from a file, and IAP needs it again only
// when the tunnel reconnects after a network drop. A tunnel therefore gets
// a token with at least 50 minutes left; an attach whose tunnel fails later
// reconnects with a new one.
func tunnel(ctx context.Context, dir, project, zone, name, port string) error {
	tok, err := keyTokenSource{ctx: ctx, project: project, cache: tokenCache(dir, project), minLife: 50 * time.Minute}.Token()
	if err != nil {
		return err
	}
	tokens := filepath.Join(dir, "tunnel-tokens")
	if err := os.MkdirAll(tokens, 0o700); err != nil {
		return err
	}
	if old, err := os.ReadDir(tokens); err == nil {
		for _, e := range old {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 70*time.Minute {
				_ = os.Remove(filepath.Join(tokens, e.Name()))
			}
		}
	}
	path := filepath.Join(tokens, fmt.Sprint(os.Getpid()))
	if err := writePrivate(path, []byte(tok.AccessToken)); err != nil {
		return err
	}
	gcloud, err := exec.LookPath("gcloud")
	if err != nil {
		return err
	}
	env := []string{"CLOUDSDK_CONFIG=" + filepath.Join(dir, "gcloud"), "CLOUDSDK_CORE_DISABLE_PROMPTS=1"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CLOUDSDK_") || strings.HasPrefix(kv, "CLOUDSDK_PYTHON") {
			env = append(env, kv)
		}
	}
	return syscall.Exec(gcloud, []string{"gcloud", "compute", "start-iap-tunnel", name, port,
		"--listen-on-stdin", "--project=" + project, "--zone=" + zone, "--verbosity=error",
		"--access-token-file=" + path}, env)
}
