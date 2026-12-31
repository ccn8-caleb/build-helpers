package docker

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/ci"
	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// TagInputs are the parts of a generated image tag.
type TagInputs struct {
	Ref   string // branch or tag name; slugged
	SHA   string // commit hash; shortened to 8 characters
	Build string // pipeline number; optional
	Dirty bool   // uncommitted changes (local builds only)
}

// TagName builds a tag of the form <ref-slug>__<sha8>[-dirty][-<build>],
// e.g. feature-login__1a2b3c4d-42. The same pipeline gives the same tag in
// every job, so a deploy job can work out what the build job pushed.
func TagName(in TagInputs) (string, error) {
	if in.SHA == "" {
		return "", fmt.Errorf("no commit hash")
	}
	slug := ci.Slug(in.Ref)
	if slug == "" {
		slug = "detached"
	}
	sha := strings.ToLower(in.SHA)
	if len(sha) > 8 {
		sha = sha[:8]
	}
	tag := slug + "__" + sha
	if in.Dirty {
		tag += "-dirty"
	}
	if in.Build != "" {
		tag += "-" + in.Build
	}
	if err := ValidateTag(tag); err != nil {
		return "", err
	}
	return tag, nil
}

// validTag is Docker's rule for a tag; see [ValidateTag].
var validTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// ValidateTag checks Docker's tag rules: up to 128 characters of letters,
// digits, "_", "." and "-", not starting with "." or "-".
func ValidateTag(tag string) error {
	if !validTag.MatchString(tag) {
		return fmt.Errorf("invalid image tag %q: use up to 128 letters, digits, _ . or -, not starting with . or -", tag)
	}
	return nil
}

// TagFlags are the --ref, --sha and --build overrides for generated tags,
// shared by tag-name, push and bh release.
type TagFlags struct{ ref, sha, build string }

// Register adds the flags to cmd.
func (f *TagFlags) Register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.ref, "ref", "", "branch or tag name for generated tags (default: from CI, else the current git branch)")
	cmd.Flags().StringVar(&f.sha, "sha", "", "commit hash for generated tags (default: from CI, else git HEAD)")
	cmd.Flags().StringVar(&f.build, "build", "", "build number for generated tags (default: the CI pipeline number)")
	for _, name := range []string{"ref", "sha", "build"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
}

// Generate returns the generated tag (see TagName) for the inputs Resolve
// finds.
func (f *TagFlags) Generate(ctx context.Context) (string, error) {
	in, err := f.Resolve(ctx)
	if err != nil {
		return "", err
	}
	return TagName(in)
}

// Resolve fills in the tag inputs: flags first, then the CI platform's
// variables, then the local git checkout.
func (f *TagFlags) Resolve(ctx context.Context) (TagInputs, error) {
	env := ci.Detect(os.Getenv)
	in := TagInputs{Ref: first(f.ref, env.Ref), SHA: first(f.sha, env.SHA), Build: first(f.build, env.Build)}
	if in.Ref == "" {
		out, err := gitOutput(ctx, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return in, err
		}
		if out != "HEAD" { // "HEAD" means a detached checkout
			in.Ref = out
		}
	}
	if in.SHA == "" {
		out, err := gitOutput(ctx, "rev-parse", "HEAD")
		if err != nil {
			return in, err
		}
		in.SHA = out
	}
	// In CI the checkout is clean by definition, and pipeline steps often
	// change files (rename env.example, generate config), which would mark
	// every tag dirty. Only local builds get the marker.
	if env.Platform == ci.Local && f.sha == "" {
		out, err := gitOutput(ctx, "status", "--porcelain")
		if err != nil {
			return in, err
		}
		in.Dirty = out != ""
	}
	return in, nil
}

// gitOutput runs git in the current directory and returns its trimmed output.
// Its error says how to do without git.
func gitOutput(ctx context.Context, args ...string) (string, error) {
	out, err := execx.Output(ctx, "", "git", args...)
	if err != nil {
		return "", fmt.Errorf("git %s: %w (outside CI, run in a git checkout or pass --ref and --sha)", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

// first returns the first of vals that isn't empty, or "".
func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// tagNameCmd is `bh docker tag-name`: it prints the tag [TagFlags.Generate]
// works out.
func tagNameCmd() *cobra.Command {
	var f TagFlags
	cmd := &cobra.Command{
		Use:   "tag-name",
		Short: "Print a unique, repeatable image tag for this commit and pipeline",
		Long: "Print an image tag of the form <branch-slug>__<sha8>[-dirty][-<build>], for example\n" +
			"feature-login__1a2b3c4d-42.\n\n" +
			"The branch, commit and build number come from GitLab CI/CD or GitHub Actions variables,\n" +
			"or from the local git checkout. Every job in the same pipeline gets the same tag, so a\n" +
			"deploy job can compute the tag a build job pushed without passing it along.\n" +
			"Local builds with uncommitted changes are marked -dirty.",
		Example: "  bh docker tag-name\n" +
			"  TAG=$(bh docker tag-name)\n" +
			"  bh docker tag-name --ref main --sha \"$(git rev-parse HEAD)\" --build 7",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tag, err := f.Generate(cmd.Context())
			if err != nil {
				return cli.Failf("%v", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), tag)
			return nil
		},
	}
	f.Register(cmd)
	return cmd
}
