// Package docker holds container image helpers: registry login on any
// cloud, generated image tags, and tagging and pushing built images.
//
// The logic is in plain functions that decide what to do without running
// anything: [ParseRegistry] works out the provider from a registry URI,
// [PlanLogin] the commands to log in with, [TagName] the generated tag and
// [ExpandTags] the final tag list. The commands call those, then run the
// result through execx. Settings that pipelines repeat in every job fall
// back to environment variables through [cli.FlagEnv].
package docker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// Command returns the `bh docker` command group.
func Command() *cobra.Command {
	return cli.Group("docker", "Registry login, image tags and pushes on any cloud", nil,
		loginCmd(),
		tagNameCmd(),
		NewPushCmd(false),
	)
}

// getenv reads secrets and CI variables; swap it in tests.
var getenv = os.Getenv

// loginFlags are shared by login and push --login.
type loginFlags struct {
	provider, username string
	passwordStdin      bool
}

// providerFlag adds --provider, backed by HOST_PROVIDER.
func providerFlag(cmd *cobra.Command, provider *string) {
	cmd.Flags().StringVarP(provider, "provider", "p", "", "cloud provider: aws, azure, gcp or generic (default: detected from the registry host)")
	cli.FlagEnv(cmd, "provider", "HOST_PROVIDER")
	_ = cmd.RegisterFlagCompletionFunc("provider", cli.FixedCompletions(Providers...))
}

// register adds --username and, for the login command, --password-stdin.
// --provider is added separately (providerFlag), since push gets it from
// ImageFlags.
func (f *loginFlags) register(cmd *cobra.Command, withStdin bool) {
	cmd.Flags().StringVarP(&f.username, "username", "u", "", "username for generic registries")
	cli.FlagEnv(cmd, "username", "DOCKER_REGISTRY_USERNAME")
	_ = cmd.RegisterFlagCompletionFunc("username", cobra.NoFileCompletions)
	if withStdin {
		cmd.Flags().BoolVar(&f.passwordStdin, "password-stdin", false, "read the generic registry password from stdin instead of DOCKER_REGISTRY_PASSWORD")
	}
}

// login logs docker in to the registry at uri.
func (f *loginFlags) login(cmd *cobra.Command, uri string) (Registry, error) {
	reg, err := ParseRegistry(uri, f.provider)
	if err != nil {
		return reg, cli.Usagef("%v", err)
	}
	creds := Credentials{Username: f.username, Password: getenv("DOCKER_REGISTRY_PASSWORD")}
	if f.passwordStdin {
		data, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return reg, err
		}
		creds.Password = strings.TrimRight(string(data), "\r\n")
	}
	if reg.Provider == ProviderGeneric && creds.Username == "" && creds.Password == "" {
		if c, ok := CIRegistryCredentials(reg.Host, getenv); ok {
			creds = c
		}
	}
	plan, err := PlanLogin(reg, creds)
	if err != nil {
		return reg, cli.Usagef("%v", err)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Logging in to %s (%s)\n", reg.Host, reg.Provider)
	if err := runLogin(cmd.Context(), plan); err != nil {
		return reg, cli.Failf("login to %s failed: %v", reg.Host, err)
	}
	return reg, nil
}

// runLogin carries out a [LoginPlan]. A token or password goes to the login
// command's stdin, never into its arguments, which are logged. A plan with
// neither (az acr login) runs without stdin.
func runLogin(ctx context.Context, plan LoginPlan) error {
	var stdin io.Reader
	switch {
	case plan.TokenCmd != nil:
		token, err := execx.Output(ctx, "", plan.TokenCmd[0], plan.TokenCmd[1:]...)
		if err != nil {
			return fmt.Errorf("%s: %w", strings.Join(plan.TokenCmd[:2], " "), err)
		}
		stdin = bytes.NewReader(bytes.TrimSpace(token))
	case plan.Password != "":
		stdin = strings.NewReader(plan.Password)
	}
	if stdin == nil {
		return execx.RunLog(ctx, "", plan.Cmd[0], plan.Cmd[1:]...)
	}
	return execx.RunInput(ctx, "", stdin, plan.Cmd[0], plan.Cmd[1:]...)
}

// loginCmd is `bh docker login`: the shared login of [loginFlags], with
// --password-stdin.
func loginCmd() *cobra.Command {
	var (
		f        loginFlags
		registry string
	)
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log docker in to a registry on AWS, Azure, GCP or anywhere else",
		Long: "Log docker in to the registry given by --registry, choosing the method from its host:\n\n" +
			"  <account>.dkr.ecr.<region>.amazonaws.com  aws ecr get-login-password, piped to docker login\n" +
			"  public.ecr.aws                            aws ecr-public get-login-password\n" +
			"  <name>.azurecr.io                         az acr login --name <name>\n" +
			"  <region>-docker.pkg.dev, gcr.io           gcloud auth print-access-token, piped to docker login\n" +
			"  anything else                             docker login with a username and password\n\n" +
			"Cloud registries use the provider's CLI, which must already be signed in (environment\n" +
			"credentials, OIDC, or a login action). For other registries the password comes from\n" +
			"DOCKER_REGISTRY_PASSWORD or --password-stdin. In GitLab CI/CD, $CI_REGISTRY uses the job's\n" +
			"registry credentials, and in GitHub Actions ghcr.io uses GITHUB_ACTOR and GITHUB_TOKEN,\n" +
			"when no username or password is set. Passwords are always passed on stdin, never as arguments.",
		Example: "  bh docker login -r 123456789012.dkr.ecr.us-east-1.amazonaws.com\n" +
			"  bh docker login -r myregistry.azurecr.io\n" +
			"  echo \"$TOKEN\" | bh docker login -r registry.example.com -u deploy --password-stdin",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := f.login(cmd, registry)
			return err
		},
	}
	registryFlag(cmd, &registry)
	providerFlag(cmd, &f.provider)
	f.register(cmd, true)
	return cmd
}

// registryFlag adds the required --registry, backed by DOCKER_REGISTRY_URI.
func registryFlag(cmd *cobra.Command, registry *string) {
	cmd.Flags().StringVarP(registry, "registry", "r", "", "registry URI, e.g. 123456789012.dkr.ecr.us-east-1.amazonaws.com or ghcr.io/acme")
	cli.FlagEnv(cmd, "registry", "DOCKER_REGISTRY_URI")
	_ = cmd.MarkFlagRequired("registry")
	_ = cmd.RegisterFlagCompletionFunc("registry", cobra.NoFileCompletions)
}
