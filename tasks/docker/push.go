package docker

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

// AutoTag in --tag stands for the generated tag (see TagName).
const AutoTag = "auto"

// SourceRef adds :latest to a local image name without a tag or digest.
func SourceRef(image string) string {
	if image == "" || strings.Contains(image, "@") || strings.Contains(lastSegment(image), ":") {
		return image
	}
	return image + ":latest"
}

// DefaultName is the destination repository name for a source image: its
// last path segment without tag or digest ("docker.io/acme/api:dev" → "api").
func DefaultName(image string) string {
	name, _, _ := strings.Cut(lastSegment(image), "@")
	name, _, _ = strings.Cut(name, ":")
	return name
}

// lastSegment is the part of an image reference after its last slash, where a
// tag's colon can't be a registry port's.
func lastSegment(image string) string {
	return image[strings.LastIndex(image, "/")+1:]
}

// ExpandTags replaces "auto" with the generated tag (computed only when
// needed), drops duplicates and checks every tag.
func ExpandTags(tags []string, auto func() (string, error)) ([]string, error) {
	var out []string
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == AutoTag {
			var err error
			if t, err = auto(); err != nil {
				return nil, err
			}
		}
		if err := ValidateTag(t); err != nil {
			return nil, err
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no tags given")
	}
	return out, nil
}

// ImageFlags are the settings that name an image in a registry: --registry,
// --source, --name, --tag and --provider, each backed by its pipeline
// variable. push and bh release share them.
type ImageFlags struct {
	Registry string   // DOCKER_REGISTRY_URI
	Source   string   // SOURCE_IMAGE: the local image
	Name     string   // DEST_IMAGE: the repository under the registry
	Tags     []string // TAG: "auto" is the generated tag
	Provider string   // HOST_PROVIDER: optional check, see ParseRegistry
	Tag      TagFlags // overrides for the generated tag
}

// Register adds the flags to cmd. For push, --source is required (it's the
// image to push) and the tag help says so; otherwise --source only gives
// --name its default, and the first tag is the one used.
func (f *ImageFlags) Register(cmd *cobra.Command, push bool) {
	srcHelp, tagHelp := "local image to push, e.g. myapp-api or myapp-api:ci",
		"tag to push; repeat or comma-separate for several; auto is the generated tag"
	if !push {
		srcHelp = "local image name, used as the default for --name"
		tagHelp = "tag to deploy, the first if several; auto is the generated tag"
	}
	short := "s"
	if !push {
		short = "" // -s is --service where images are deployed
	}
	cmd.Flags().StringVarP(&f.Source, "source", short, "", srcHelp)
	cli.FlagEnv(cmd, "source", "SOURCE_IMAGE")
	_ = cmd.RegisterFlagCompletionFunc("source", completeLocalImages)
	if push {
		_ = cmd.MarkFlagRequired("source")
	}
	registryFlag(cmd, &f.Registry)
	cmd.Flags().StringVarP(&f.Name, "name", "n", "", "repository name under the registry (default: the source image name)")
	cli.FlagEnv(cmd, "name", "DEST_IMAGE")
	_ = cmd.RegisterFlagCompletionFunc("name", cobra.NoFileCompletions)
	cmd.Flags().StringSliceVarP(&f.Tags, "tag", "t", []string{AutoTag}, tagHelp)
	cli.FlagEnv(cmd, "tag", "TAG")
	_ = cmd.RegisterFlagCompletionFunc("tag", cli.FixedCompletions(AutoTag, "stable", "latest"))
	providerFlag(cmd, &f.Provider)
	f.Tag.Register(cmd)
}

// Image is a resolved image: where it goes and under which tags.
type Image struct {
	Registry Registry
	Repo     string   // <registry URI>/<name>
	Tags     []string // "auto" replaced by the generated tag
}

// Ref returns the reference for the first tag: what gets deployed.
func (i Image) Ref() string { return i.Repo + ":" + i.Tags[0] }

// Resolve works out the registry, repository and tags. Bad settings are
// usage errors (exit 2).
func (f *ImageFlags) Resolve(ctx context.Context) (Image, error) {
	name := f.Name
	if name == "" {
		name = DefaultName(f.Source)
	}
	if name == "" {
		return Image{}, cli.Usagef("no image name: set --name (DEST_IMAGE) or --source (SOURCE_IMAGE)")
	}
	reg, err := ParseRegistry(f.Registry, f.Provider)
	if err != nil {
		return Image{}, cli.Usagef("%v", err)
	}
	tags, err := ExpandTags(f.Tags, func() (string, error) { return f.Tag.Generate(ctx) })
	if err != nil {
		return Image{}, cli.Usagef("%v", err)
	}
	return Image{Registry: reg, Repo: reg.URI + "/" + name, Tags: tags}, nil
}

// NewPushCmd builds the push command. bh release push is the same command
// with login on by default.
func NewPushCmd(loginByDefault bool) *cobra.Command {
	var (
		lf    loginFlags
		img   ImageFlags
		login bool
	)
	cmd := &cobra.Command{
		Use:   "push",
		Short: "Tag a locally built image and push it to a registry under one or more tags",
		Long: "Tag the local image --source as <registry>/<name>:<tag> for every --tag, and push each one.\n" +
			"The pushed references are printed to stdout, one per line.\n\n" +
			"A source without a tag means :latest. --name defaults to the source's last path segment,\n" +
			"so myapp-api pushes to <registry>/myapp-api. The tag \"auto\" (the default) is the\n" +
			"generated tag from 'bh docker tag-name'; add fixed tags such as stable alongside it.\n" +
			"With --login, logs in first, as 'bh docker login' does.\n\n" +
			"Every flag also reads an environment variable, so a pipeline can set them once as CI\n" +
			"variables and run plain 'bh docker push --login'.",
		Example: "  bh docker push -s myapp-api -r 123456789012.dkr.ecr.us-east-1.amazonaws.com --login\n" +
			"  bh docker push -s myapp-api:ci -n api -t auto -t stable -r ghcr.io/acme\n" +
			"  # with SOURCE_IMAGE, DOCKER_REGISTRY_URI and TAG set as CI variables:\n" +
			"  bh docker push --login",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			image, err := img.Resolve(ctx)
			if err != nil {
				return err
			}
			if login {
				lf.provider = img.Provider
				if _, err := lf.login(cmd, img.Registry); err != nil {
					return err
				}
			}
			src := SourceRef(img.Source)
			for _, t := range image.Tags {
				dest := image.Repo + ":" + t
				if err := execx.RunLog(ctx, "", "docker", "tag", src, dest); err != nil {
					return cli.Failf("tagging %s as %s: %v", src, dest, err)
				}
				if err := execx.RunLog(ctx, "", "docker", "push", dest); err != nil {
					return cli.Failf("pushing %s: %v", dest, err)
				}
				fmt.Fprintln(cmd.OutOrStdout(), dest)
			}
			return nil
		},
	}
	img.Register(cmd, true)
	loginHelp := "log in to the registry before pushing"
	if loginByDefault {
		loginHelp += "; --login=false to skip"
	}
	cmd.Flags().BoolVar(&login, "login", loginByDefault, loginHelp)
	lf.register(cmd, false)
	return cmd
}

// completeLocalImages lists local images for --source. It gives up quietly
// if docker is missing or slow.
func completeLocalImages(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}").Output()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var images []string
	for _, img := range strings.Fields(string(out)) {
		if !strings.Contains(img, "<none>") && strings.HasPrefix(img, toComplete) {
			images = append(images, img)
		}
	}
	return images, cobra.ShellCompDirectiveNoFileComp
}
