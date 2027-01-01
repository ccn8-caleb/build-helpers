package secrets

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// load runs Load on a file with this content and a fake vals that answers
// with reply. It fails the test if anything vals prints is passed on.
func load(t *testing.T, content string, reply clitest.Reply) (*Set, error) {
	t.Helper()
	env := clitest.New(t)
	env.On("vals", reply, "eval -f")
	file := filepath.Join(env.Dir(), "env.yaml")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var shown bytes.Buffer
	before := execx.Stderr
	execx.Stderr = &shown
	defer func() { execx.Stderr = before }()
	s, err := Load(context.Background(), file)
	if shown.Len() > 0 {
		t.Errorf("shown: %q", shown.String())
	}
	return s, err
}

func TestLoad(t *testing.T) {
	s, err := load(t, `
DB_PASSWORD: ref+openbao://secret/shop/db#/password
DB_URL: postgres://ref+openbao://secret/shop/db#/user+:ref+awssecrets://shop/db+@db:5432/shop
TOKEN: secretref+awssecrets://shop/api#/token
LOG_LEVEL: info
PORT: 1000000
DEBUG: true
NONE: ""
`, clitest.Reply{Stderr: "awssecrets: successfully retrieved key=shop/api\n",
		Stdout: `{"DB_PASSWORD":"hunter2","DB_URL":"postgres://shopuser:p4ss%w@db:5432/shop","TOKEN":"abc","LOG_LEVEL":"info","PORT":1000000,"DEBUG":true,"NONE":""}`})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"DB_PASSWORD=hunter2", "DB_URL=postgres://shopuser:p4ss%w@db:5432/shop", "DEBUG=true",
		"LOG_LEVEL=info", "NONE=", "PORT=1000000", "TOKEN=abc"}
	if !reflect.DeepEqual(s.Env(), want) {
		t.Errorf("Env = %q", s.Env())
	}
	// A variable with two stores counts for both; one without an address for none.
	if !reflect.DeepEqual(s.Stores, map[string]int{"openbao": 2, "awssecrets": 2}) {
		t.Errorf("Stores = %v", s.Stores)
	}
	already := map[string]string{"LOG_LEVEL": "debug", "PORT": "1000000", "HOME": "/"}
	lookup := func(k string) (string, bool) { v, ok := already[k]; return v, ok }
	if got := s.Replaces(lookup); !reflect.DeepEqual(got, []string{"LOG_LEVEL"}) {
		t.Errorf("Replaces = %v", got)
	}
}

func TestLoadErrors(t *testing.T) {
	const ref = "X: ref+openbao://secret/a#/b\n"
	for name, c := range map[string]struct{ file, out, want string }{
		"empty secret":      {ref, `{"X":""}`, "X: the secret is empty"},
		"empty part":        {"X: user:ref+openbao://secret/a#/b\n", `{"X":"user:"}`, "X: the secret is empty"},
		"no value":          {ref, `{"X":null}`, "X: has no value"},
		"missing from vals": {ref, `{}`, "X: has no value"},
		"a whole secret":    {ref, `{"X":{"b":"s3cret"}}`, "X: isn't a single value"},
		"NUL":               {ref, `{"X":"s3c\u0000ret"}`, "X: has a NUL byte"},
		"not JSON":          {ref, `s3cret`, "isn't JSON"},
		"unknown store":     {"X: a:ref+opnbao://secret/a#/b\n", `{"X":"a:ref+opnbao://secret/a#/b"}`, `X: vals doesn't know a store called "opnbao"`},
		"no variables":      {"# nothing\n", `{}`, "has no variables"},
		"not a map":         {"X=s3cret\n", `{}`, "isn't a vals file"},
		"bad name":          {"X=s3cret: c\n", `{}`, "can't be a variable's"},
	} {
		_, err := load(t, c.file, clitest.Reply{Stdout: c.out})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		} else if strings.Contains(err.Error(), "s3c") {
			t.Errorf("%s: the error has the secret: %v", name, err)
		}
	}

	env := clitest.New(t)
	file := filepath.Join(env.Dir(), "env.yaml")
	if _, err := Load(context.Background(), file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	os.WriteFile(file, []byte(ref), 0o600)
	if _, err := Load(context.Background(), file); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("no vals: %v", err)
	}
}

// TestLoadExplains gives Load the messages of vals 0.54.0, with a secret
// added to each. The error says which variable and why, and nothing of
// vals' message.
func TestLoadExplains(t *testing.T) {
	const file = "A: ref+openbao://secret/a?secret_id=s3cret#/b\nB: x:ref+awssecrets://b#/k\nC: plain\n"
	const a, b = "expand openbao://secret/a?secret_id=s3cret#/b: ", "expand awssecrets://b#/k: "
	for message, want := range map[string]string{
		a + "no value found for key b":                                                             "A (openbao): the store doesn't have it",
		a + `no secret found for path "secret/a"`:                                                  "A (openbao): the store doesn't have it",
		b + "operation error Secrets Manager: ResourceNotFoundException: nope":                     "B (awssecrets): the store doesn't have it",
		b + "error while parsing secret for key \"b\" as yaml: cannot unmarshal !!str `s3cret...`": "B (awssecrets): the secret has no keys",
		b + "api error ExpiredTokenException: expired":                                             "B (awssecrets): the sign-in has expired",
		b + "operation error Secrets Manager: GetSecretValue, failed to resolve service endpoint, endpoint rule error, Invalid Configuration: Missing Region":                                                     "B (awssecrets): no AWS region is set",
		"panic: failed to get shared config profile, nope\n\ngoroutine 1 [running]:":                                                                                                                              "the AWS profile doesn't exist",
		b + "api error AccessDeniedException: not authorized":                                                                                                                                                     "B (awssecrets): permission denied",
		b + "api error AccessDeniedException: Access to KMS is not allowed":                                                                                                                                       "B (awssecrets): permission denied to the KMS key",
		b + "api error AccessDeniedException: User: x is not authorized to perform: kms:Decrypt on resource: y":                                                                                                   "B (awssecrets): permission denied to the KMS key",
		b + "DefaultAzureCredential: failed to acquire a token.\nClientSecretCredential authentication failed.\nAADSTS7000215: Invalid client secret provided.\nAzureCLICredential: ERROR: Please run 'az login'": "B (awssecrets): the sign-in has expired, or isn't valid",
		a + "Error making API request.\n\nCode: 403. Errors:\n\n* permission denied":                                                                                                                              "A (openbao): permission denied",
		a + `token_env configured to read openbao token from envvar "T", but it isn't set`:                                                                                                                        "A (openbao): the job isn't signed in",
		a + `Get "http://127.0.0.1:1/v1/secret/data/a": dial tcp: connect: connection refused`:                                                                                                                    "A (openbao): couldn't reach the store",
		a + "something new":            "A (openbao): vals failed for a reason bh doesn't know",
		"panic: something else s3cret": "vals failed for a reason bh doesn't know",
	} {
		_, err := load(t, file, clitest.Reply{Stdout: "s3cret", Stderr: message + " s3cret\n", Exit: 1})
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q:\n got %v\nwant %s", message, err, want)
		} else if strings.Contains(err.Error(), "s3c") {
			t.Errorf("%q: the error has the secret: %v", message, err)
		}
	}
}

func TestVersion(t *testing.T) {
	env := clitest.New(t)
	if v := Version(context.Background()); v != "" {
		t.Errorf("without vals: %q", v)
	}
	env.On("vals", clitest.Reply{Stdout: "Version: 0.54.0\nGit Commit: 941531\n"}, "version")
	if v := Version(context.Background()); v != "0.54.0" {
		t.Errorf("version = %q", v)
	}
}
