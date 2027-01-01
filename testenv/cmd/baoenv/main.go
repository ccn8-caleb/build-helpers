// Command baoenv runs a command with short-lived cloud credentials from an
// OpenBao server, for local real-cloud test runs. Any server works once it
// has the AWS and Azure secrets engines, a role for the consumer in each and
// a token for it (the guide below has the commands):
//
//	go run ./testenv/cmd/baoenv -cloud aws -- make testenv-aws-cycle
//	E2E_SECRETS=openbao make e2e-azure        # the same, through the Makefile
//
// It reads OPENBAO_ADDR (default http://127.0.0.1:8200) and OPENBAO_TOKEN or
// OPENBAO_TOKEN_FILE. For aws it gets STS credentials for the consumer's role
// and sets AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and AWS_SESSION_TOKEN. For
// azure it gets a new client secret on the consumer's app, sets ARM_CLIENT_ID,
// ARM_CLIENT_SECRET, ARM_TENANT_ID and ARM_SUBSCRIPTION_ID, and signs az in
// with them in a temporary AZURE_CONFIG_DIR, so your own az session is left
// alone. When the command ends it revokes the credentials (for Azure that
// deletes the secret) and removes the temporary directory. Credentials are
// never printed or written to disk outside that directory.
//
// See docs/guides/reference-environments.md#local-credentials-from-openbao.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// main checks the flags and exits with the code of the command it ran, or 1
// when the credentials couldn't be set up (2 for bad usage or no token).
func main() {
	cloud := flag.String("cloud", "", "aws or azure")
	consumer := flag.String("consumer", "build-helpers", "the consumer's name in OpenBao (its engine roles and policy)")
	ttl := flag.String("ttl", "3h", "how long the credentials should live (up to the role's maximum)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: baoenv -cloud aws|azure [-consumer name] [-ttl 3h] -- command [args...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if (*cloud != "aws" && *cloud != "azure") || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	code, err := run(*cloud, *consumer, *ttl, flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "baoenv:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

// bao is a minimal OpenBao HTTP API client.
type bao struct {
	addr, token string
	http        *http.Client
}

// newBao returns a client for the server and token in the environment. The
// token can come from a file, so it needn't be in a shell's history.
func newBao() (*bao, error) {
	addr := os.Getenv("OPENBAO_ADDR")
	if addr == "" {
		addr = "http://127.0.0.1:8200"
	}
	token := os.Getenv("OPENBAO_TOKEN")
	if token == "" {
		file := os.Getenv("OPENBAO_TOKEN_FILE")
		if file == "" {
			return nil, errors.New("set OPENBAO_TOKEN_FILE to the file with the consumer's token, or OPENBAO_TOKEN (setup: https://build-docs.concatn8.com/guides/reference-environments/#local-credentials-from-openbao)")
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		token = strings.TrimSpace(string(raw))
	}
	return &bao{addr: strings.TrimSuffix(addr, "/"), token: token, http: &http.Client{Timeout: 2 * time.Minute}}, nil
}

// secret is an OpenBao response: its data and, for credentials, the lease.
type secret struct {
	LeaseID string         `json:"lease_id"`
	Data    map[string]any `json:"data"`
	Errors  []string       `json:"errors"`
}

// call makes one API request and decodes the answer. An error names the
// request and gives OpenBao's reason, with a hint for the two usual causes:
// the server isn't running, or the token can't read that path.
func (b *bao) call(ctx context.Context, method, path string, query url.Values) (secret, error) {
	u := b.addr + "/v1/" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return secret{}, err
	}
	req.Header.Set("X-Vault-Token", b.token)
	resp, err := b.http.Do(req)
	if err != nil {
		return secret{}, fmt.Errorf("OpenBao at %s: %w (is OpenBao running?)", b.addr, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var s secret
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &s); err != nil {
			return secret{}, fmt.Errorf("%s %s: unreadable response (HTTP %d)", method, path, resp.StatusCode)
		}
	}
	if resp.StatusCode >= 300 {
		// OpenBao's errors can be multi-line ("1 error occurred:\n\t* ..."); one line reads better.
		msg := strings.Join(strings.Fields(strings.Join(s.Errors, "; ")), " ")
		if resp.StatusCode == http.StatusForbidden {
			msg += " (has the token expired, or does its policy not allow this path?)"
		}
		return secret{}, fmt.Errorf("%s %s: HTTP %d %s", method, path, resp.StatusCode, msg)
	}
	return s, nil
}

// str returns the first of keys whose value in m is a string that isn't
// empty, or "".
func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// AWSEnv turns the AWS engine's STS credentials into the variables the aws
// CLI and Terraform read. OpenBao and Vault have named the session token
// both security_token and session_token, so either is accepted.
func AWSEnv(data map[string]any) (map[string]string, error) {
	env := map[string]string{
		"AWS_ACCESS_KEY_ID":     str(data, "access_key"),
		"AWS_SECRET_ACCESS_KEY": str(data, "secret_key"),
		"AWS_SESSION_TOKEN":     str(data, "session_token", "security_token"),
	}
	for k, v := range env {
		if v == "" {
			return nil, fmt.Errorf("the AWS engine's response has no value for %s", k)
		}
	}
	return env, nil
}

// AzureEnv turns the Azure engine's client secret and its (non-secret)
// config into the variables Terraform's azurerm provider reads.
func AzureEnv(creds, config map[string]any) (map[string]string, error) {
	env := map[string]string{
		"ARM_CLIENT_ID":       str(creds, "client_id"),
		"ARM_CLIENT_SECRET":   str(creds, "client_secret"),
		"ARM_TENANT_ID":       str(config, "tenant_id"),
		"ARM_SUBSCRIPTION_ID": str(config, "subscription_id"),
	}
	for k, v := range env {
		if v == "" {
			return nil, fmt.Errorf("OpenBao's Azure engine gave no value for %s", k)
		}
	}
	return env, nil
}

// cleared are variables that would otherwise point the CLIs at other
// credentials than the ones baoenv sets.
var cleared = []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "ARM_USE_OIDC", "ARM_USE_MSI", "ARM_USE_CLI"}

// environ returns the current environment with env set and cleared unset.
func environ(base []string, env map[string]string) []string {
	var out []string
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, replaced := env[k]; replaced {
			continue
		}
		skip := false
		for _, c := range cleared {
			if k == c {
				skip = true
			}
		}
		if !skip {
			out = append(out, kv)
		}
	}
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// run gets the credentials for cloud, runs command with them in its
// environment, and returns the command's exit code. The deferred calls revoke
// the lease and remove az's directory however it ends.
func run(cloud, consumer, ttl string, command []string) (int, error) {
	b, err := newBao()
	if err != nil {
		return 2, err
	}
	ctx := context.Background()
	var (
		env    map[string]string
		leases []string
	)
	switch cloud {
	case "aws":
		s, err := b.call(ctx, http.MethodGet, "aws/creds/"+consumer, url.Values{"ttl": {ttl}})
		if err != nil {
			return 1, err
		}
		leases = append(leases, s.LeaseID)
		if env, err = AWSEnv(s.Data); err != nil {
			return 1, err
		}
		fmt.Fprintf(os.Stderr, "baoenv: AWS credentials for %s from OpenBao (lease %s)\n", consumer, shortLease(s.LeaseID))
	case "azure":
		creds, err := b.call(ctx, http.MethodGet, "azure/creds/"+consumer, nil)
		if err != nil {
			return 1, err
		}
		leases = append(leases, creds.LeaseID)
		defer revoke(b, leases) // the secret exists from here on
		config, err := b.call(ctx, http.MethodGet, "azure/config", nil)
		if err != nil {
			return 1, err
		}
		if env, err = AzureEnv(creds.Data, config.Data); err != nil {
			return 1, err
		}
		dir, err := os.MkdirTemp("", "baoenv-az-")
		if err != nil {
			return 1, err
		}
		defer os.RemoveAll(dir)
		env["AZURE_CONFIG_DIR"] = dir
		fmt.Fprintf(os.Stderr, "baoenv: a new Azure secret for %s from OpenBao (lease %s); signing az in\n", consumer, shortLease(creds.LeaseID))
		if err := azLogin(ctx, environ(os.Environ(), env), env); err != nil {
			return 1, err
		}
	}
	if cloud == "aws" {
		defer revoke(b, leases)
	}
	return runCommand(command, environ(os.Environ(), env))
}

// azLogin signs az in as the engine's new secret. Entra ID can take a
// while to accept a new secret, so it retries for up to three minutes. The
// secret goes to az as an argument, which is visible to other processes of
// this user while az runs; az has no stdin option for it.
func azLogin(ctx context.Context, env []string, vals map[string]string) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		cmd := exec.CommandContext(ctx, "az", "login", "--service-principal", "--username", vals["ARM_CLIENT_ID"],
			"--password", vals["ARM_CLIENT_SECRET"], "--tenant", vals["ARM_TENANT_ID"], "--output", "none")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err == nil {
			set := exec.CommandContext(ctx, "az", "account", "set", "--subscription", vals["ARM_SUBSCRIPTION_ID"])
			set.Env = env
			if out, err := set.CombinedOutput(); err != nil {
				return fmt.Errorf("az account set: %v: %s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("az login with the new secret kept failing: %v: %s", err, strings.TrimSpace(string(out)))
		}
		time.Sleep(10 * time.Second)
	}
}

// runCommand runs the command with env, passing Ctrl-C and SIGTERM on to
// it, and returns its exit code.
func runCommand(command []string, env []string) (int, error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		return 127, err
	}
	go func() {
		for s := range sigs {
			_ = cmd.Process.Signal(s)
		}
	}()
	err := cmd.Wait()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	case err != nil:
		return 1, err
	}
	return 0, nil
}

// revoke ends the leases. For Azure, OpenBao then deletes the secret; STS
// credentials can't be revoked early and simply expire.
func revoke(b *bao, leases []string) {
	for _, id := range leases {
		if id == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err := b.call(ctx, http.MethodPut, "sys/leases/revoke/"+id, nil)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "baoenv: couldn't revoke lease %s, it expires on its own: %v\n", shortLease(id), err)
			continue
		}
		fmt.Fprintf(os.Stderr, "baoenv: revoked lease %s\n", shortLease(id))
	}
}

// shortLease shortens a lease ID for logs: its path and the first characters of its ID.
func shortLease(id string) string {
	i := strings.LastIndex(id, "/")
	if i < 0 || len(id)-i <= 9 {
		return id
	}
	return id[:i+9] + "…"
}
