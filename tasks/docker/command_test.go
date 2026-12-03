package docker

import (
	"strings"
	"testing"

	"github.com/ccn8-caleb/build-helpers/internal/clitest"
)

// These tests run the bh docker commands end to end against fake docker,
// git and cloud CLIs.

const sha = "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"

func TestTagNameFromGit(t *testing.T) {
	env := clitest.New(t)
	env.On("git", clitest.Reply{Stdout: "feature/Login\n"}, "rev-parse --abbrev-ref HEAD")
	env.On("git", clitest.Reply{Stdout: sha + "\n"}, "rev-parse HEAD")
	env.On("git", clitest.Reply{Stdout: " M main.go\n"}, "status --porcelain")

	r := env.Run(Command(), "docker", "tag-name")
	env.Expect(r, 0)
	if r.Stdout != "feature-login__1a2b3c4d-dirty\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestTagNameDetachedAndOverrides(t *testing.T) {
	env := clitest.New(t)
	env.On("git", clitest.Reply{Stdout: "HEAD\n"}, "--abbrev-ref")
	env.On("git", clitest.Reply{Stdout: sha + "\n"}, "rev-parse HEAD")
	env.On("git", clitest.Reply{}, "status")
	r := env.Run(Command(), "docker", "tag-name", "--build", "7")
	env.Expect(r, 0)
	if r.Stdout != "detached__1a2b3c4d-7\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}

	// --ref and --sha need no git at all, and aren't marked dirty.
	env = clitest.New(t)
	r = env.Run(Command(), "docker", "tag-name", "--ref", "main", "--sha", sha)
	env.Expect(r, 0)
	if r.Stdout != "main__1a2b3c4d\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
}

func TestTagNameFromCI(t *testing.T) {
	env := clitest.New(t)
	env.Set("GITLAB_CI", "true")
	env.Set("CI_COMMIT_REF_NAME", "release/2.0")
	env.Set("CI_COMMIT_SHA", sha)
	env.Set("CI_PIPELINE_IID", "42")
	r := env.Run(Command(), "docker", "tag-name")
	env.Expect(r, 0)
	if r.Stdout != "release-2-0__1a2b3c4d-42\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	env.MustNotCall("git")
}

func TestTagNameOutsideGit(t *testing.T) {
	env := clitest.New(t)
	env.On("git", clitest.Reply{Exit: 128, Stderr: "fatal: not a git repository\n"})
	r := env.Run(Command(), "docker", "tag-name")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "pass --ref and --sha") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
}

func TestLogin(t *testing.T) {
	t.Run("generic, password from the environment", func(t *testing.T) {
		env := clitest.New(t)
		env.Set("DOCKER_REGISTRY_PASSWORD", "pw")
		env.On("docker", clitest.Reply{})
		r := env.Run(Command(), "docker", "login", "-r", "registry.example.com/team", "-u", "deploy")
		env.Expect(r, 0)
		if c := env.MustCall("docker", "login --username deploy --password-stdin registry.example.com"); c.Stdin != "pw" {
			t.Errorf("stdin = %q", c.Stdin)
		}
		if strings.Contains(r.Stderr, "pw") {
			t.Error("password logged")
		}
	})
	t.Run("generic, --password-stdin", func(t *testing.T) {
		env := clitest.New(t)
		env.On("docker", clitest.Reply{})
		env.Expect(env.RunStdin("s3cret\n", Command(), "docker", "login", "-r", "registry.example.com", "-u", "deploy", "--password-stdin"), 0)
		if c := env.MustCall("docker", "login"); c.Stdin != "s3cret" {
			t.Errorf("stdin = %q, want the password without its newline", c.Stdin)
		}
	})
	t.Run("GitLab's own registry", func(t *testing.T) {
		env := clitest.New(t)
		env.Set("CI_REGISTRY", "registry.gitlab.com")
		env.Set("CI_REGISTRY_USER", "gitlab-ci-token")
		env.Set("CI_REGISTRY_PASSWORD", "job-token")
		env.On("docker", clitest.Reply{})
		env.Expect(env.Run(Command(), "docker", "login", "-r", "registry.gitlab.com/acme/app"), 0)
		if c := env.MustCall("docker", "--username gitlab-ci-token"); c.Stdin != "job-token" {
			t.Errorf("stdin = %q", c.Stdin)
		}
	})
	t.Run("gcp", func(t *testing.T) {
		env := clitest.New(t)
		env.On("gcloud", clitest.Reply{Stdout: "ya29.token\n"}, "auth print-access-token")
		env.On("docker", clitest.Reply{})
		env.Expect(env.Run(Command(), "docker", "login", "-r", "europe-docker.pkg.dev/proj/repo"), 0)
		if c := env.MustCall("docker", "login --username oauth2accesstoken --password-stdin europe-docker.pkg.dev"); c.Stdin != "ya29.token" {
			t.Errorf("stdin = %q", c.Stdin)
		}
	})
	t.Run("token command fails", func(t *testing.T) {
		env := clitest.New(t)
		env.On("aws", clitest.Reply{Exit: 255, Stderr: "Unable to locate credentials\n"})
		r := env.Run(Command(), "docker", "login", "-r", "public.ecr.aws/acme")
		env.Expect(r, 1)
		if !strings.Contains(r.Stderr, "login to public.ecr.aws failed: aws ecr-public: exit status 255") {
			t.Errorf("stderr:\n%s", r.Stderr)
		}
		env.MustNotCall("docker")
	})
}

func TestPush(t *testing.T) {
	env := clitest.New(t)
	env.Set("DOCKER_REGISTRY_URI", "ghcr.io/acme")
	env.On("docker", clitest.Reply{})
	r := env.Run(Command(), "docker", "push", "-s", "api:ci", "-n", "web", "-t", "v1,stable", "-t", "v1")
	env.Expect(r, 0)
	if r.Stdout != "ghcr.io/acme/web:v1\nghcr.io/acme/web:stable\n" {
		t.Errorf("stdout = %q", r.Stdout)
	}
	env.MustCall("docker", "tag api:ci ghcr.io/acme/web:stable")
	env.MustNotCall("docker", "login")

	env = clitest.New(t)
	env.On("docker", clitest.Reply{Exit: 1, Stderr: "No such image: api:latest\n"}, "tag")
	r = env.Run(Command(), "docker", "push", "-s", "api", "-r", "ghcr.io/acme", "-t", "v1")
	env.Expect(r, 1)
	if !strings.Contains(r.Stderr, "tagging api:latest as ghcr.io/acme/api:v1") {
		t.Errorf("stderr:\n%s", r.Stderr)
	}
	env.MustNotCall("docker", "push")
}

func TestCommandUsage(t *testing.T) {
	for _, args := range [][]string{
		{"docker", "login"}, // no registry
		{"docker", "login", "-r", "registry.example.com"},                            // no credentials
		{"docker", "login", "-r", "myreg.azurecr.io", "-p", "aws"},                   // provider mismatch
		{"docker", "push", "-r", "ghcr.io/acme"},                                     // no source
		{"docker", "push", "-s", "api", "-r", "ghcr.io/acme", "-t", "-bad"},          // invalid tag
		{"docker", "push", "-s", "api", "-r", "ghcr.io/acme", "-p", "nope"},          // unknown provider
		{"docker", "push", "-s", "api", "-r", "ghcr.io/acme", "-t", "v1", "--login"}, // no credentials
		{"docker", "tag-name", "extra"},
	} {
		env := clitest.New(t)
		if r := env.Run(Command(), args...); r.Code != 2 {
			t.Errorf("%q: exit %d, want 2\n%s", args, r.Code, r.Stderr)
		}
		if len(env.Calls()) != 0 {
			t.Errorf("%q: tools called on bad usage", args)
		}
	}
}

func TestCompleteLocalImages(t *testing.T) {
	env := clitest.New(t)
	env.On("docker", clitest.Reply{Stdout: "api:ci\napi:latest\n<none>:<none>\nweb:dev\n"}, "image ls")
	r := env.Run(Command(), "__complete", "docker", "push", "-s", "api")
	if got, _, _ := strings.Cut(r.Stdout, ":4"); got != "api:ci\napi:latest\n" {
		t.Errorf("completion = %q", r.Stdout)
	}
	env = clitest.New(t)
	r = env.Run(Command(), "__complete", "docker", "push", "-s", "")
	if strings.TrimSpace(r.Stdout) != ":4" {
		t.Errorf("completion without docker = %q", r.Stdout)
	}
}
