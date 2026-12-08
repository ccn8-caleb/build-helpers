package changelog

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	"github.com/ccn8-caleb/build-helpers/internal/execx"
)

func checkCmd() *cobra.Command {
	var (
		base string
		uf   unitFlags
	)
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check the change files, and that a pull request adds one",
		Long: "Parse every change file in --dir (default changes/): each needs ### headings from Added,\n" +
			"Changed, Deprecated, Removed, Fixed and Security, with list items under them.\n\n" +
			"With --base, also fail unless the commits since that ref add or change a change file:\n" +
			"the check for a pull request into development. Changes that don't need a changelog line\n" +
			"(a typo, CI tweaks) skip the check, for example with a label in the workflow.\n\n" +
			"With --units, every unit's changes/ is checked, and with --base, every unit with a\n" +
			"changed file (other than its own changes/, CHANGELOG.md and VERSION) needs a change\n" +
			"file of its own. Changes outside the units need none.",
		Example: "  bh changelog check\n" +
			"  bh changelog check --base origin/development\n" +
			"  bh changelog check --base origin/development --units 'modules/*/*'",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			units, err := uf.resolve(cmd, false)
			if err != nil {
				return err
			}
			ctx, log := cmd.Context(), cmd.ErrOrStderr()
			total := 0
			for _, u := range units {
				_, paths, err := ReadFragments(u.Changes)
				if err != nil {
					return cli.Failf("%v", err)
				}
				total += len(paths)
			}
			if base != "" {
				var changed []string
				if uf.units != "" {
					out, err := execx.Output(ctx, "", "git", "diff", "--name-only", base+"...HEAD")
					if err != nil {
						return cli.Failf("git diff against %s: %v", base, err)
					}
					changed = strings.Fields(string(out))
				}
				var missing []string
				for _, u := range units {
					if uf.units != "" && !touches(u, changed) {
						continue
					}
					added, err := addedFragments(ctx, base, u.Changes)
					if err != nil {
						return cli.Failf("%v", err)
					}
					if added == 0 {
						missing = append(missing, u.Changes)
					}
				}
				switch {
				case len(missing) == 1 && uf.units == "":
					return cli.Failf("no change file: add one under %s/ describing this change for the changelog (see %s/README.md)", missing[0], missing[0])
				case len(missing) > 0:
					return cli.Failf("no change file for %d changed unit(s): add one under each of\n  %s/", len(missing), strings.Join(missing, "/\n  "))
				}
			}
			if uf.units != "" {
				fmt.Fprintf(log, "%d change file(s) in %d unit(s), all valid\n", total, len(units))
			} else {
				fmt.Fprintf(log, "%d change file(s) in %s, all valid\n", total, units[0].Changes)
			}
			return nil
		},
	}
	uf.add(cmd, "dir")
	cmd.Flags().StringVar(&base, "base", "", "require a change file added or changed since this git ref")
	_ = cmd.RegisterFlagCompletionFunc("base", cobra.NoFileCompletions)
	return cmd
}

// touches reports whether any of the changed paths is in u's directory,
// other than its change files, changelog and version file, which a
// release writes.
func touches(u Unit, changed []string) bool {
	dir := filepath.ToSlash(u.Dir) + "/"
	own := map[string]bool{filepath.ToSlash(u.Changelog): true, filepath.ToSlash(u.VersionFile): true}
	changes := filepath.ToSlash(u.Changes) + "/"
	for _, p := range changed {
		if strings.HasPrefix(p, dir) && !own[p] && !strings.HasPrefix(p, changes) {
			return true
		}
	}
	return false
}

// addedFragments counts the change files in dir that the commits since
// base add or change.
func addedFragments(ctx context.Context, base, dir string) (int, error) {
	out, err := execx.Output(ctx, "", "git", "diff", "--name-only", "--diff-filter=AM", base+"...HEAD", "--", dir)
	if err != nil {
		return 0, fmt.Errorf("git diff against %s: %v", base, err)
	}
	added := 0
	for _, f := range strings.Fields(string(out)) {
		if isFragment(filepath.Base(f)) {
			added++
		}
	}
	return added, nil
}

// releaseOptions are release's flags other than the unit's files.
type releaseOptions struct {
	title, summary, date, releasedRef string
	minor, allowEmpty                 bool
}

func releaseCmd() *cobra.Command {
	var (
		uf unitFlags
		o  releaseOptions
	)
	cmd := &cobra.Command{
		Use:   "release",
		Short: "Turn the change files into the next version and its CHANGELOG.md entry",
		Long: "Prepare a release: work out the version, write the change files into its CHANGELOG.md\n" +
			"entry, and delete them. Prints the version.\n\n" +
			"If the version in --version-file is already released, it's bumped by one patch (or with\n" +
			"--minor, one minor) and a new entry is added above the newest one, headed by --title. If\n" +
			"it isn't released yet (an earlier run prepared it, or it's a first release), the change\n" +
			"files are added to its entry, which is created if there's none yet, and the version stays.\n" +
			"With no change files, an unreleased version means there's nothing more to do; a released\n" +
			"one fails, since there's nothing to release, unless --allow-empty makes it a maintenance\n" +
			"release (for changes users don't see, such as CI).\n\n" +
			"Released means a git tag <--tag-prefix>v<version> exists, or with --released-ref, that\n" +
			"ref's version file has the same version (for deployed sites without tags). --version-file\n" +
			"holds a Go `const Version = \"x.y.z\"`, a JavaScript `export const APP_VERSION = 'x.y.z';`,\n" +
			"or only the version. A leading \"Release:\" or \"Release x.y.z:\" in --title is dropped, so a\n" +
			"pull request title can be passed as it is.\n\n" +
			"With --units, each unit with change files is released on its own, as above, and units\n" +
			"with none are left alone: having nothing to release isn't a failure. It prints a line per\n" +
			"unit released, its directory and version.",
		Example: "  bh changelog release --version-file internal/version/version.go --title \"Release: faster deploys\"\n" +
			"  bh changelog release --version-file site/js/core/version.js --released-ref origin/master --title \"Bookshelf\" --minor\n" +
			"  bh changelog release --units 'modules/*/*' --title \"Zone spread for EKS\"",
		Args:              cli.Args(cobra.NoArgs),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			units, err := uf.resolve(cmd, true)
			if err != nil {
				return err
			}
			if uf.units != "" && o.allowEmpty {
				return cli.Usagef("--allow-empty and --units can't be used together: units with no change files aren't released")
			}
			if o.date == "" {
				o.date = time.Now().UTC().Format("2006-01-02")
			}
			log, out := cmd.ErrOrStderr(), cmd.OutOrStdout()
			if uf.units == "" {
				version, err := release(cmd.Context(), log, units[0], o, false)
				if err != nil {
					return err
				}
				fmt.Fprintln(out, version)
				return nil
			}
			released := 0
			for _, u := range units {
				version, err := release(cmd.Context(), log, u, o, true)
				if err != nil {
					return err
				}
				if version != "" {
					released++
					fmt.Fprintf(out, "%s %s\n", u.Dir, version)
				}
			}
			if released == 0 {
				fmt.Fprintf(log, "no unit has change files: nothing to release\n")
			}
			return nil
		},
	}
	uf.add(cmd, "version-file", "changelog", "dir", "tag-prefix")
	f := cmd.Flags()
	f.StringVar(&o.title, "title", "", "the entry's title, e.g. the release pull request's title")
	f.StringVar(&o.summary, "summary", "", "a paragraph under the entry's heading on what the release is about")
	f.StringVar(&o.date, "date", "", "the entry's date, YYYY-MM-DD (default: today, UTC)")
	f.StringVar(&o.releasedRef, "released-ref", "", "git ref whose version file is the released version (default: check git tags)")
	f.BoolVar(&o.minor, "minor", false, "bump the minor number: a milestone, called out on purpose")
	f.BoolVar(&o.allowEmpty, "allow-empty", false, "with no change files, make a maintenance release instead of failing")
	for _, name := range []string{"title", "summary", "date", "released-ref"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	return cmd
}

// release prepares u's release and returns its version. With skipEmpty, a
// unit with no change files is left alone and "" returned; without it,
// that's a failure for a released version (unless o.allowEmpty) and
// nothing to do for an unreleased one.
func release(ctx context.Context, log io.Writer, u Unit, o releaseOptions, skipEmpty bool) (string, error) {
	changes, paths, err := ReadFragments(u.Changes)
	if err != nil {
		return "", cli.Failf("%v", err)
	}
	if len(paths) == 0 && skipEmpty {
		return "", nil
	}
	src, err := os.ReadFile(u.VersionFile)
	if err != nil {
		return "", cli.Failf("version file: %v", err)
	}
	current, err := ReadVersion(string(src))
	if err != nil {
		return "", cli.Failf("%s: %v", u.VersionFile, err)
	}
	released, err := isReleased(ctx, u, current, o.releasedRef)
	if err != nil {
		return "", cli.Failf("%v", err)
	}
	if len(paths) == 0 && released && o.allowEmpty {
		changes = Maintenance
		fmt.Fprintf(log, "no change files: a maintenance release (--allow-empty)\n")
	} else if len(paths) == 0 {
		if released {
			return "", cli.Failf("nothing to release: %s is released and %s/ has no change files (--allow-empty makes a maintenance release)", current, u.Changes)
		}
		fmt.Fprintf(log, "%s isn't released yet and there are no new change files: nothing to do\n", current)
		return current, nil
	}

	old, err := os.ReadFile(u.Changelog)
	switch {
	case os.IsNotExist(err) && u.Dir != "":
		old = []byte("# Changelog\n\n") // a unit's first release
	case err != nil:
		return "", cli.Failf("changelog: %v", err)
	}
	version := current
	if released {
		if version, err = NextVersion(current, o.minor); err != nil {
			return "", cli.Failf("%v", err)
		}
	} else if o.minor {
		fmt.Fprintf(log, "%s isn't released yet, so --minor changes nothing\n", current)
	}
	if !hasEntry(string(old), version) && Title(o.title) == "" {
		return "", cli.Usagef("--title is required for a new release")
	}
	updated, err := Insert(string(old), Entry{Version: version, Date: o.date, Title: Title(o.title), Summary: o.summary, Changes: changes})
	if err != nil {
		return "", cli.Failf("%s: %v", u.Changelog, err)
	}
	if version != current {
		newSrc, err := SetVersion(string(src), version)
		if err != nil {
			return "", cli.Failf("%s: %v", u.VersionFile, err)
		}
		if err := os.WriteFile(u.VersionFile, []byte(newSrc), 0o644); err != nil {
			return "", err
		}
		fmt.Fprintf(log, "%s: %s -> %s\n", u.VersionFile, current, version)
	}
	if err := os.WriteFile(u.Changelog, []byte(updated), 0o644); err != nil {
		return "", err
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil {
			return "", err
		}
	}
	if len(paths) > 0 {
		fmt.Fprintf(log, "%s: %s entry from %d change file(s): %s\n", u.Changelog, version, len(paths), strings.Join(paths, ", "))
	} else {
		fmt.Fprintf(log, "%s: %s maintenance entry\n", u.Changelog, version)
	}
	return version, nil
}

// hasEntry reports whether the changelog has an entry for version.
func hasEntry(changelog, version string) bool {
	for _, m := range entryHeading.FindAllStringSubmatch(changelog, -1) {
		if m[1] == version {
			return true
		}
	}
	return false
}

// isReleased reports whether version is released: tagged u.Tag(version),
// or with ref set, the version in ref's copy of the version file.
func isReleased(ctx context.Context, u Unit, version, ref string) (bool, error) {
	if ref == "" {
		out, err := execx.Output(ctx, "", "git", "tag", "--list", u.Tag(version))
		if err != nil {
			return false, fmt.Errorf("listing git tags: %w", err)
		}
		return strings.TrimSpace(string(out)) != "", nil
	}
	out, err := execx.Output(ctx, "", "git", "show", ref+":"+filepath.ToSlash(u.VersionFile))
	if err != nil {
		return false, fmt.Errorf("reading %s at %s: %w", u.VersionFile, ref, err)
	}
	theirs, err := ReadVersion(string(out))
	if err != nil {
		return false, fmt.Errorf("%s at %s: %w", u.VersionFile, ref, err)
	}
	return theirs == version, nil
}

func tagCmd() *cobra.Command {
	var (
		uf    unitFlags
		name  string
		check bool
	)
	cmd := &cobra.Command{
		Use:   "tag [COMMIT]",
		Short: "Tag a release, or check that its version isn't released yet",
		Long: "Tag COMMIT (default HEAD) <--tag-prefix>v<version>, with the version from --version-file,\n" +
			"and push the tag to origin: the last step of a release, run on the release branch. The tag\n" +
			"is annotated with the changelog entry's title. Safe to re-run: a tag that already points at\n" +
			"COMMIT is left alone.\n\n" +
			"A tag on another commit means the version was already released, so the version wasn't\n" +
			"bumped: that fails, before anything is tagged. --check runs only that check: the version\n" +
			"gate, for a workflow to run before it deploys.\n\n" +
			"With --units, each unit whose version has no tag yet is tagged, and units whose version is\n" +
			"already tagged are skipped: those didn't change in this release.",
		Example: "  bh changelog tag --check --version-file internal/version/version.go\n" +
			"  bh changelog tag \"$GITHUB_SHA\" --version-file internal/version/version.go --name bh\n" +
			"  bh changelog tag \"$GITHUB_SHA\" --units 'modules/*/*'",
		Args:              cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: cli.NoFileCompletions,
		RunE: func(cmd *cobra.Command, args []string) error {
			units, err := uf.resolve(cmd, true)
			if err != nil {
				return err
			}
			ctx, log := cmd.Context(), cmd.ErrOrStderr()
			commit := "HEAD"
			if len(args) == 1 {
				commit = args[0]
			}
			out, err := execx.Output(ctx, "", "git", "rev-parse", "--verify", commit+"^{commit}")
			if err != nil {
				return cli.Failf("commit %s: %v", commit, err)
			}
			commit = strings.TrimSpace(string(out))

			var todo []tagPlan
			for _, u := range units {
				p, err := planTag(ctx, u, commit)
				if err != nil {
					return cli.Failf("%v", err)
				}
				switch {
				case p.existing == commit:
					fmt.Fprintf(log, "%s already tags %s; nothing to do\n", p.tag, commit[:7])
				case p.existing != "" && uf.units != "":
					fmt.Fprintf(log, "%s: %s is already released\n", u.Dir, p.version)
				case p.existing != "":
					return cli.Failf("%s was already released on %s: every release needs a new version (bh changelog release prepares it)", p.tag, p.existing[:7])
				default:
					fmt.Fprintf(log, "%s is a new release\n", p.tag)
					todo = append(todo, p)
				}
			}
			if check {
				return nil
			}
			for _, p := range todo {
				if err := createTag(ctx, p, commit, name); err != nil {
					return cli.Failf("%v", err)
				}
				fmt.Fprintf(log, "tagged %s as %s and pushed it\n", commit[:7], p.tag)
			}
			return nil
		},
	}
	uf.add(cmd, "version-file", "changelog", "tag-prefix")
	cmd.Flags().StringVar(&name, "name", "", "what the tag message calls the project, e.g. bh (default: the unit's directory, or nothing)")
	_ = cmd.RegisterFlagCompletionFunc("name", cobra.NoFileCompletions)
	cmd.Flags().BoolVar(&check, "check", false, "only check that the version isn't released on another commit; tag nothing")
	return cmd
}

// tagPlan is a unit's release tag, and the commit it already points at on
// origin, if any.
type tagPlan struct {
	unit         Unit
	version, tag string
	existing     string // the commit, or "" when origin has no such tag
}

// planTag reads u's version and looks its tag up on origin.
func planTag(ctx context.Context, u Unit, commit string) (tagPlan, error) {
	src, err := os.ReadFile(u.VersionFile)
	if err != nil {
		return tagPlan{}, fmt.Errorf("version file: %w", err)
	}
	version, err := ReadVersion(string(src))
	if err != nil {
		return tagPlan{}, fmt.Errorf("%s: %w", u.VersionFile, err)
	}
	p := tagPlan{unit: u, version: version, tag: u.Tag(version)}
	// An annotated tag is listed twice; the peeled "^{}" line, the commit,
	// comes last.
	out, err := execx.Output(ctx, "", "git", "ls-remote", "origin", "refs/tags/"+p.tag, "refs/tags/"+p.tag+"^{}")
	if err != nil {
		return tagPlan{}, fmt.Errorf("looking up %s on origin: %w", p.tag, err)
	}
	if lines := strings.Split(strings.TrimSpace(string(out)), "\n"); lines[0] != "" {
		p.existing = strings.Fields(lines[len(lines)-1])[0]
	}
	return p, nil
}

// stagePattern finds a Go version file's `const Stage = "alpha"`.
var stagePattern = regexp.MustCompile(`(?m)^\s*const Stage\s*=\s*"([^"]*)"`)

// createTag makes p's annotated tag on commit, titled from its changelog
// entry, and pushes it. A local tag of the same name is reused if it
// points at commit, and never moved if it doesn't.
func createTag(ctx context.Context, p tagPlan, commit, name string) error {
	changelog, err := os.ReadFile(p.unit.Changelog)
	if err != nil {
		return fmt.Errorf("changelog: %w", err)
	}
	heading := regexp.MustCompile(`(?m)^## \[` + regexp.QuoteMeta(p.version) + `\] — [0-9-]+ — (.+)$`)
	m := heading.FindStringSubmatch(string(changelog))
	if m == nil {
		return fmt.Errorf("%s has no '## [%s] — date — title' entry", p.unit.Changelog, p.version)
	}
	if name == "" {
		name = p.unit.Dir
	}
	label := p.version
	if src, err := os.ReadFile(p.unit.VersionFile); err == nil {
		if s := stagePattern.FindStringSubmatch(string(src)); s != nil && s[1] != "" {
			label += " " + s[1]
		}
	}
	if name != "" {
		label = name + " " + label
	}

	out, err := execx.Output(ctx, "", "git", "tag", "--list", p.tag)
	if err != nil {
		return fmt.Errorf("listing git tags: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		local, err := execx.Output(ctx, "", "git", "rev-parse", p.tag+"^{commit}")
		if err != nil {
			return fmt.Errorf("reading local tag %s: %w", p.tag, err)
		}
		if got := strings.TrimSpace(string(local)); got != commit {
			return fmt.Errorf("a local tag %s points at %s, not %s: delete it (git tag -d %s) and re-run", p.tag, got[:7], commit[:7], p.tag)
		}
	} else if err := execx.Run(ctx, "", "git", "tag", "-a", p.tag, commit,
		"-m", label+": "+m[1], "-m", "Release notes: "+filepath.ToSlash(p.unit.Changelog)+" at "+p.tag+"."); err != nil {
		return fmt.Errorf("creating %s: %w", p.tag, err)
	}
	if err := execx.Run(ctx, "", "git", "push", "origin", "refs/tags/"+p.tag); err != nil {
		return fmt.Errorf("pushing %s: %w", p.tag, err)
	}
	return nil
}
