package docker

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseRegistry(t *testing.T) {
	tests := []struct {
		uri, provider string
		want          Registry
		wantErr       string
	}{
		{uri: "123456789012.dkr.ecr.us-east-1.amazonaws.com", want: Registry{
			URI: "123456789012.dkr.ecr.us-east-1.amazonaws.com", Host: "123456789012.dkr.ecr.us-east-1.amazonaws.com",
			Provider: "aws", Region: "us-east-1"}},
		{uri: "https://123456789012.dkr.ecr-fips.us-gov-west-1.amazonaws.com/team/", want: Registry{
			URI: "123456789012.dkr.ecr-fips.us-gov-west-1.amazonaws.com/team", Host: "123456789012.dkr.ecr-fips.us-gov-west-1.amazonaws.com",
			Provider: "aws", Region: "us-gov-west-1"}},
		{uri: "public.ecr.aws/acme", want: Registry{URI: "public.ecr.aws/acme", Host: "public.ecr.aws", Provider: "aws", Region: "us-east-1", Public: true}},
		{uri: "myreg.azurecr.io", provider: "azure", want: Registry{URI: "myreg.azurecr.io", Host: "myreg.azurecr.io", Provider: "azure", Name: "myreg"}},
		{uri: "us-central1-docker.pkg.dev/proj/repo", want: Registry{URI: "us-central1-docker.pkg.dev/proj/repo", Host: "us-central1-docker.pkg.dev", Provider: "gcp"}},
		{uri: "eu.gcr.io/proj", want: Registry{URI: "eu.gcr.io/proj", Host: "eu.gcr.io", Provider: "gcp"}},
		{uri: "ghcr.io/acme", want: Registry{URI: "ghcr.io/acme", Host: "ghcr.io", Provider: "generic"}},
		{uri: "registry.local:5000", want: Registry{URI: "registry.local:5000", Host: "registry.local:5000", Provider: "generic"}},
		// Forcing generic drops the cloud details.
		{uri: "myreg.azurecr.io", provider: "generic", want: Registry{URI: "myreg.azurecr.io", Host: "myreg.azurecr.io", Provider: "generic"}},
		// HOST_PROVIDER is a safety check: it must match the registry.
		{uri: "ghcr.io/acme", provider: "aws", wantErr: "is not an Amazon ECR host"},
		{uri: "myreg.azurecr.io", provider: "aws", wantErr: "is an Azure Container Registry host"},
		{uri: "ghcr.io", provider: "digitalocean", wantErr: "unknown provider"},
		{uri: "", wantErr: "no registry"},
	}
	for _, tt := range tests {
		got, err := ParseRegistry(tt.uri, tt.provider)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseRegistry(%q, %q) error = %v, want %q", tt.uri, tt.provider, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("ParseRegistry(%q, %q) = %+v, %v; want %+v", tt.uri, tt.provider, got, err, tt.want)
		}
	}
}

func TestPlanLogin(t *testing.T) {
	ecr, _ := ParseRegistry("123456789012.dkr.ecr.eu-west-2.amazonaws.com", "")
	pub, _ := ParseRegistry("public.ecr.aws/acme", "")
	acr, _ := ParseRegistry("myreg.azurecr.io", "")
	gar, _ := ParseRegistry("europe-docker.pkg.dev/p/r", "")
	gen, _ := ParseRegistry("registry.example.com", "")

	tests := []struct {
		reg   Registry
		creds Credentials
		want  LoginPlan
	}{
		{ecr, Credentials{}, LoginPlan{
			TokenCmd: []string{"aws", "ecr", "get-login-password", "--region", "eu-west-2"},
			Cmd:      []string{"docker", "login", "--username", "AWS", "--password-stdin", ecr.Host}}},
		{pub, Credentials{}, LoginPlan{
			TokenCmd: []string{"aws", "ecr-public", "get-login-password", "--region", "us-east-1"},
			Cmd:      []string{"docker", "login", "--username", "AWS", "--password-stdin", "public.ecr.aws"}}},
		{acr, Credentials{}, LoginPlan{Cmd: []string{"az", "acr", "login", "--name", "myreg"}}},
		{gar, Credentials{}, LoginPlan{
			TokenCmd: []string{"gcloud", "auth", "print-access-token"},
			Cmd:      []string{"docker", "login", "--username", "oauth2accesstoken", "--password-stdin", "europe-docker.pkg.dev"}}},
		{gen, Credentials{"deploy", "s3cret"}, LoginPlan{
			Password: "s3cret",
			Cmd:      []string{"docker", "login", "--username", "deploy", "--password-stdin", "registry.example.com"}}},
	}
	for _, tt := range tests {
		got, err := PlanLogin(tt.reg, tt.creds)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("PlanLogin(%s) = %+v, %v; want %+v", tt.reg.Host, got, err, tt.want)
		}
		for _, arg := range got.Cmd {
			if tt.creds.Password != "" && arg == tt.creds.Password {
				t.Errorf("password passed as an argument: %v", got.Cmd)
			}
		}
	}
	if _, err := PlanLogin(gen, Credentials{Username: "deploy"}); err == nil {
		t.Error("generic login without a password should fail")
	}
}

func TestCIRegistryCredentials(t *testing.T) {
	gitlab := map[string]string{"CI_REGISTRY": "registry.gitlab.com", "CI_REGISTRY_USER": "gitlab-ci-token", "CI_REGISTRY_PASSWORD": "tok"}
	github := map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_ACTOR": "octo", "GITHUB_TOKEN": "ghs_x"}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	if c, ok := CIRegistryCredentials("registry.gitlab.com", env(gitlab)); !ok || c != (Credentials{"gitlab-ci-token", "tok"}) {
		t.Errorf("gitlab: %+v %v", c, ok)
	}
	if _, ok := CIRegistryCredentials("ghcr.io", env(gitlab)); ok {
		t.Error("gitlab credentials offered for ghcr.io")
	}
	if c, ok := CIRegistryCredentials("ghcr.io", env(github)); !ok || c != (Credentials{"octo", "ghs_x"}) {
		t.Errorf("github: %+v %v", c, ok)
	}
	delete(github, "GITHUB_TOKEN") // not exported to the step
	if _, ok := CIRegistryCredentials("ghcr.io", env(github)); ok {
		t.Error("ok without GITHUB_TOKEN")
	}
}

func TestTagName(t *testing.T) {
	tests := []struct {
		in   TagInputs
		want string
	}{
		{TagInputs{Ref: "feature/Login", SHA: "1A2B3C4D5E6F7788", Build: "42"}, "feature-login__1a2b3c4d-42"},
		{TagInputs{Ref: "main", SHA: "abc1234"}, "main__abc1234"},
		{TagInputs{Ref: "main", SHA: "1a2b3c4d5e", Dirty: true}, "main__1a2b3c4d-dirty"},
		{TagInputs{SHA: "1a2b3c4d5e", Build: "3"}, "detached__1a2b3c4d-3"},
		{TagInputs{Ref: "v1.2.0", SHA: "1a2b3c4d5e"}, "v1-2-0__1a2b3c4d"},
	}
	for _, tt := range tests {
		if got, err := TagName(tt.in); err != nil || got != tt.want {
			t.Errorf("TagName(%+v) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
	if _, err := TagName(TagInputs{Ref: "main"}); err == nil {
		t.Error("TagName without a SHA should fail")
	}
}

func TestValidateTag(t *testing.T) {
	for _, ok := range []string{"stable", "v1.2.3", "main__1a2b3c4d-42", "_x", strings.Repeat("a", 128)} {
		if err := ValidateTag(ok); err != nil {
			t.Errorf("ValidateTag(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-x", ".x", "feature/x", "a b", strings.Repeat("a", 129)} {
		if ValidateTag(bad) == nil {
			t.Errorf("ValidateTag(%q) passed", bad)
		}
	}
}

func TestImageNames(t *testing.T) {
	refs := map[string]string{
		"myapp-api":                    "myapp-api:latest",
		"myapp-api:ci":                 "myapp-api:ci",
		"registry.local:5000/team/app": "registry.local:5000/team/app:latest",
		"app@sha256:abc":               "app@sha256:abc",
		"docker.io/acme/api:dev":       "docker.io/acme/api:dev",
	}
	for in, want := range refs {
		if got := SourceRef(in); got != want {
			t.Errorf("SourceRef(%q) = %q, want %q", in, got, want)
		}
	}
	names := map[string]string{
		"myapp-api":                    "myapp-api",
		"docker.io/acme/api:dev":       "api",
		"registry.local:5000/team/app": "app",
		"app@sha256:abc":               "app",
	}
	for in, want := range names {
		if got := DefaultName(in); got != want {
			t.Errorf("DefaultName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExpandTags(t *testing.T) {
	calls := 0
	auto := func() (string, error) { calls++; return "main__1a2b3c4d-7", nil }

	got, err := ExpandTags([]string{"auto", "stable", " stable", "auto"}, auto)
	if err != nil || !reflect.DeepEqual(got, []string{"main__1a2b3c4d-7", "stable"}) {
		t.Errorf("ExpandTags = %v, %v", got, err)
	}

	calls = 0
	if _, err := ExpandTags([]string{"stable"}, auto); err != nil || calls != 0 {
		t.Errorf("fixed tags: err %v, auto called %d times (want 0: no git or CI needed)", err, calls)
	}
	if _, err := ExpandTags([]string{"feature/x"}, auto); err == nil {
		t.Error("invalid tag accepted")
	}
	if _, err := ExpandTags([]string{"auto"}, func() (string, error) { return "", errors.New("no git") }); err == nil {
		t.Error("auto error swallowed")
	}
}
