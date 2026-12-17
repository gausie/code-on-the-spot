package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/term"
)

// A repository's secrets live in the login keychain as one generic password
// of this service, with the repository's name as its account: a JSON object
// from environment variable name to value. On every connect spot writes them
// to RAM on the VM (/run/spot/env/<repo>, gone on every stop), where the
// login shells of the repository's sessions export them.
const secretsService = "code-on-the-spot-secrets"

var errNotInKeychain = errors.New("not in the keychain")

var validEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func envPath(r repo) string { return "/run/spot/env/" + r.name }

func loadSecrets(r repo) (map[string]string, error) {
	data, err := keychainLoad(secretsService, r.name)
	if errors.Is(err, errNotInKeychain) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	if err := json.Unmarshal(data, &secrets); err != nil {
		return nil, fmt.Errorf("secrets of %s in the keychain: %w", r.name, err)
	}
	return secrets, nil
}

func saveSecrets(r repo, secrets map[string]string) error {
	data, err := json.Marshal(secrets)
	if err != nil {
		return err
	}
	return keychainSave(secretsService, r.name, "spot secrets ("+r.name+")", data)
}

// envFile is the shell script the VM's login shells source.
func envFile(secrets map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(secrets)) {
		fmt.Fprintf(&b, "export %s=%s\n", k, shellQuote(secrets[k]))
	}
	return b.String()
}

// readSecret reads a value from the terminal without echo, or from a pipe
// (such as `op read op://...`) without its trailing newline.
func readSecret(in *os.File, name string) (string, error) {
	var data []byte
	var err error
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprintf(os.Stderr, "value of %s: ", name)
		data, err = term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		data, err = io.ReadAll(in)
	}
	if err != nil {
		return "", err
	}
	v := strings.TrimRight(string(data), "\r\n")
	if v == "" {
		return "", fmt.Errorf("empty value for %s", name)
	}
	return v, nil
}

// pushSecrets writes the repository's secrets to RAM on the VM, or removes
// the file when there are none. Values go through stdin, never the command
// line.
func (a *App) pushSecrets(r repo) error {
	secrets, err := loadSecrets(r)
	if err != nil {
		return err
	}
	path := shellQuote(envPath(r))
	script := "rm -f " + path
	if len(secrets) > 0 {
		script = "umask 077; mkdir -p /run/spot/env; cat > " + path + ".tmp && mv " + path + ".tmp " + path
	}
	cmd := a.ssh(nil, script)
	cmd.Stdin = strings.NewReader(envFile(secrets))
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// secret runs spot secret set|rm|ls for the current repository and hands
// a change to the VM right away when it is running.
func (a *App) secret(ctx context.Context, args []string) error {
	r, err := currentRepo()
	if err != nil {
		return err
	}
	secrets, err := loadSecrets(r)
	if err != nil {
		return err
	}
	if args[0] == "ls" {
		for _, k := range slices.Sorted(maps.Keys(secrets)) {
			fmt.Println(k)
		}
		return nil
	}
	name := args[1]
	if !validEnvName.MatchString(name) {
		return fmt.Errorf("invalid name %q: letters, digits and _, not starting with a digit", name)
	}
	switch args[0] {
	case "set":
		v, err := readSecret(os.Stdin, name)
		if err != nil {
			return err
		}
		secrets[name] = v
	case "rm":
		if _, ok := secrets[name]; !ok {
			return fmt.Errorf("no secret %s for %s", name, r.name)
		}
		delete(secrets, name)
	}
	if err := saveSecrets(r, secrets); err != nil {
		return err
	}
	inst, err := a.instance(ctx)
	if err != nil {
		return err
	}
	if inst == nil || inst.Status != "RUNNING" {
		a.say("stored; %s gets the change at its next start", a.cfg.Name)
		return nil
	}
	// ensureUp forwards the secrets with the other credentials.
	a.allowStart = false
	if err := a.ensureUp(ctx); err != nil {
		return err
	}
	a.say("%s has the change; new shells and harness starts of %s pick it up,", a.cfg.Name, r.name)
	a.say("a running harness reloads with: . %s", envPath(r))
	return nil
}
