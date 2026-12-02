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

func pushCmd() *cobra.Command {
	var (
		lf                     loginFlags
		tf                     tagFlags
		registry, source, name string
		tags                   []string
		login                  bool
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
			if name == "" {
				name = DefaultName(source)
			}
			pushTags, err := ExpandTags(tags, func() (string, error) {
				in, err := tf.resolve(ctx)
				if err != nil {
					return "", err
				}
				return TagName(in)
			})
			if err != nil {
				return cli.Usagef("%v", err)
			}

			reg, err := ParseRegistry(registry, lf.provider)
			if err != nil {
				return cli.Usagef("%v", err)
			}
			if login {
				if _, err := lf.login(cmd, registry); err != nil {
					return err
				}
			}

			src := SourceRef(source)
			for _, t := range pushTags {
				dest := reg.URI + "/" + name + ":" + t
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
	cmd.Flags().StringVarP(&source, "source", "s", "", "local image to push, e.g. myapp-api or myapp-api:ci")
	cli.FlagEnv(cmd, "source", "SOURCE_IMAGE")
	_ = cmd.MarkFlagRequired("source")
	_ = cmd.RegisterFlagCompletionFunc("source", completeLocalImages)
	registryFlag(cmd, &registry)
	cmd.Flags().StringVarP(&name, "name", "n", "", "repository name under the registry (default: the source image name)")
	cli.FlagEnv(cmd, "name", "DEST_IMAGE")
	_ = cmd.RegisterFlagCompletionFunc("name", cobra.NoFileCompletions)
	cmd.Flags().StringSliceVarP(&tags, "tag", "t", []string{AutoTag}, "tag to push; repeat or comma-separate for several; auto is the generated tag")
	cli.FlagEnv(cmd, "tag", "TAG")
	_ = cmd.RegisterFlagCompletionFunc("tag", cli.FixedCompletions(AutoTag, "stable", "latest"))
	cmd.Flags().BoolVar(&login, "login", false, "log in to the registry before pushing")
	lf.register(cmd, false)
	tf.register(cmd)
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
