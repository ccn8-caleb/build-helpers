package docker

import (
	"fmt"
	"regexp"
	"strings"
)

// Providers bh knows how to log in to. "" means detect from the registry.
const (
	ProviderAWS     = "aws"
	ProviderAzure   = "azure"
	ProviderGCP     = "gcp"
	ProviderGeneric = "generic"
)

// Providers lists the values accepted by --provider.
var Providers = []string{ProviderAWS, ProviderAzure, ProviderGCP, ProviderGeneric}

// Registry is a container registry parsed from a URI such as
// 123456789012.dkr.ecr.us-east-1.amazonaws.com or ghcr.io/acme.
type Registry struct {
	URI      string // without scheme or trailing slash; images go under it
	Host     string // the part docker logs in to
	Provider string // aws, azure, gcp or generic
	Region   string // AWS only, from the ECR host; "" for ECR Public, which has no region
	Name     string // Azure only, the registry name (the first label of <name>.azurecr.io)
	Public   bool   // AWS only, ECR Public (public.ecr.aws)
}

// ecrHost matches a private Amazon ECR host (standard, FIPS or China) and
// captures its region.
var ecrHost = regexp.MustCompile(`^\d{12}\.dkr\.ecr(?:-fips)?\.([a-z0-9-]+)\.amazonaws\.com(?:\.cn)?$`)

// ParseRegistry reads a registry URI and works out its cloud provider from
// the host. provider, when not empty, must agree with what the host shows,
// or be "generic" to log in with a username and password regardless.
func ParseRegistry(uri, provider string) (Registry, error) {
	uri = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(uri, "https://"), "http://"), "/")
	if uri == "" {
		return Registry{}, fmt.Errorf("no registry given")
	}
	host, _, _ := strings.Cut(uri, "/")
	r := Registry{URI: uri, Host: host, Provider: ProviderGeneric}

	switch {
	case ecrHost.MatchString(host):
		r.Provider, r.Region = ProviderAWS, ecrHost.FindStringSubmatch(host)[1]
	case host == "public.ecr.aws":
		r.Provider, r.Public = ProviderAWS, true
	case strings.HasSuffix(host, ".azurecr.io"):
		r.Provider, r.Name = ProviderAzure, strings.TrimSuffix(host, ".azurecr.io")
	case strings.HasSuffix(host, "-docker.pkg.dev"), host == "gcr.io", strings.HasSuffix(host, ".gcr.io"):
		r.Provider = ProviderGCP
	}

	switch provider {
	case "", r.Provider:
	case ProviderGeneric:
		r.Provider, r.Region, r.Name, r.Public = ProviderGeneric, "", "", false
	case ProviderAWS, ProviderAzure, ProviderGCP:
		if r.Provider == ProviderGeneric {
			return Registry{}, fmt.Errorf("provider is %s, but %s is not %s", provider, host, expectedHost[provider])
		}
		return Registry{}, fmt.Errorf("provider is %s, but %s is %s", provider, host, expectedHost[r.Provider])
	default:
		return Registry{}, fmt.Errorf("unknown provider %q (want one of %s)", provider, strings.Join(Providers, ", "))
	}
	return r, nil
}

// expectedHost describes each cloud's registry hosts, for the error when
// --provider and the registry disagree.
var expectedHost = map[string]string{
	ProviderAWS:   "an Amazon ECR host (<account>.dkr.ecr.<region>.amazonaws.com or public.ecr.aws)",
	ProviderAzure: "an Azure Container Registry host (<name>.azurecr.io)",
	ProviderGCP:   "a Google registry host (<region>-docker.pkg.dev or gcr.io)",
}

// Credentials for generic registries.
type Credentials struct {
	Username string
	Password string
}

// LoginPlan is how to log in to one registry: optionally run TokenCmd and
// feed its output to Cmd's stdin, or feed Password to it.
type LoginPlan struct {
	TokenCmd []string // prints a short-lived password, e.g. aws ecr get-login-password
	Password string   // a known password, piped to stdin (never an argument)
	Cmd      []string // the login command
}

// PlanLogin decides how to log in to r. Cloud registries use the provider's
// CLI, which must already be authenticated; generic registries need
// credentials.
func PlanLogin(r Registry, creds Credentials) (LoginPlan, error) {
	dockerLogin := func(user string) []string {
		return []string{"docker", "login", "--username", user, "--password-stdin", r.Host}
	}
	switch r.Provider {
	case ProviderAWS:
		sub, region := "ecr", r.Region
		if r.Public {
			sub, region = "ecr-public", "us-east-1" // the only region that hands out its passwords
		}
		return LoginPlan{
			TokenCmd: []string{"aws", sub, "get-login-password", "--region", region},
			Cmd:      dockerLogin("AWS"),
		}, nil
	case ProviderAzure:
		// az configures docker itself.
		return LoginPlan{Cmd: []string{"az", "acr", "login", "--name", r.Name}}, nil
	case ProviderGCP:
		return LoginPlan{
			TokenCmd: []string{"gcloud", "auth", "print-access-token"},
			Cmd:      dockerLogin("oauth2accesstoken"),
		}, nil
	}
	if creds.Username == "" || creds.Password == "" {
		return LoginPlan{}, fmt.Errorf("no credentials for %s: set a username and a password (see bh docker login --help)", r.Host)
	}
	return LoginPlan{Password: creds.Password, Cmd: dockerLogin(creds.Username)}, nil
}

// CIRegistryCredentials returns the credentials a CI platform provides for
// its own registry when host is that registry: GitLab's CI_REGISTRY_USER and
// CI_REGISTRY_PASSWORD for $CI_REGISTRY, or GITHUB_ACTOR and GITHUB_TOKEN for
// ghcr.io. ok is false when neither applies.
func CIRegistryCredentials(host string, getenv func(string) string) (c Credentials, ok bool) {
	if reg := getenv("CI_REGISTRY"); reg != "" && reg == host {
		c = Credentials{getenv("CI_REGISTRY_USER"), getenv("CI_REGISTRY_PASSWORD")}
	} else if host == "ghcr.io" && getenv("GITHUB_ACTIONS") == "true" {
		c = Credentials{getenv("GITHUB_ACTOR"), getenv("GITHUB_TOKEN")}
	}
	return c, c.Username != "" && c.Password != ""
}
