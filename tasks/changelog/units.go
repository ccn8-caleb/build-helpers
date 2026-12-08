package changelog

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Unit is one thing that's released on its own: a version file, the
// changelog its entries go into, the directory of its change files, and
// the prefix of its release tags. A repository with one version is one
// Unit; a repository of modules released one by one has a Unit per module
// ([FindUnits]).
type Unit struct {
	Dir         string // the unit's directory with --units; "" for a single unit
	VersionFile string
	Changelog   string
	Changes     string // directory of change files
	TagPrefix   string // tags are TagPrefix + "v" + version
}

// Tag returns the unit's release tag for version.
func (u Unit) Tag(version string) string { return u.TagPrefix + "v" + version }

// Name is how output names the unit: its directory, or its version file.
func (u Unit) Name() string {
	if u.Dir != "" {
		return u.Dir
	}
	return u.VersionFile
}

// UnitFile is the version file that marks a directory as a unit for
// [FindUnits]: a file holding only the version, x.y.z.
const UnitFile = "VERSION"

// FindUnits returns a [Unit] for every directory matching pattern (a
// filepath.Glob pattern such as modules/*/*) that holds a [UnitFile]:
// version in D/VERSION, changelog D/CHANGELOG.md, change files in
// D/changes, tags D/v<version>. Finding none is an error, so a mistyped
// pattern doesn't pass as "nothing changed".
func FindUnits(pattern string) ([]Unit, error) {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("--units %q: %w", pattern, err)
	}
	sort.Strings(matches)
	var units []Unit
	for _, d := range matches {
		if st, err := os.Stat(filepath.Join(d, UnitFile)); err != nil || st.IsDir() {
			continue
		}
		d = filepath.Clean(d)
		units = append(units, Unit{
			Dir:         d,
			VersionFile: filepath.Join(d, UnitFile),
			Changelog:   filepath.Join(d, "CHANGELOG.md"),
			Changes:     filepath.Join(d, "changes"),
			TagPrefix:   filepath.ToSlash(d) + "/",
		})
	}
	if len(units) == 0 {
		return nil, fmt.Errorf("--units %q: no directory with a %s file", pattern, UnitFile)
	}
	return units, nil
}

// unitFlags are the flags that say what's released: one unit, given by
// its files, or --units.
type unitFlags struct {
	versionFile, changelog, dir, tagPrefix, units string
}

// add registers the flags. Only the flags in single are added, besides
// --units: check has no version file, for example.
func (f *unitFlags) add(cmd *cobra.Command, single ...string) {
	fl := cmd.Flags()
	for _, name := range single {
		switch name {
		case "version-file":
			fl.StringVar(&f.versionFile, "version-file", "", "file holding the version: a Go const Version, a JavaScript APP_VERSION, or only the version (a VERSION file)")
			_ = cmd.MarkFlagFilename("version-file")
		case "changelog":
			fl.StringVar(&f.changelog, "changelog", "CHANGELOG.md", "changelog to write the entry into")
			_ = cmd.MarkFlagFilename("changelog", "md")
		case "dir":
			fl.StringVar(&f.dir, "dir", "changes", "directory of change files")
			_ = cmd.MarkFlagDirname("dir")
		case "tag-prefix":
			fl.StringVar(&f.tagPrefix, "tag-prefix", "", "prefix of the release tags, before v<version>")
			_ = cmd.RegisterFlagCompletionFunc("tag-prefix", cobra.NoFileCompletions)
		}
	}
	fl.StringVar(&f.units, "units", "", "release each directory matching this glob that has a VERSION file on its own, e.g. 'modules/*/*'")
	_ = cmd.RegisterFlagCompletionFunc("units", cobra.NoFileCompletions)
}

// resolve returns the units the flags name. With --units, none of the
// single-unit flags may be set; without it, --version-file is required
// when versionRequired.
func (f *unitFlags) resolve(cmd *cobra.Command, versionRequired bool) ([]Unit, error) {
	if f.units != "" {
		for _, name := range []string{"version-file", "changelog", "dir", "tag-prefix"} {
			if fl := cmd.Flags().Lookup(name); fl != nil && fl.Changed {
				return nil, cli.Usagef("--%s and --units can't be used together: each unit has its own", name)
			}
		}
		units, err := FindUnits(f.units)
		if err != nil {
			return nil, cli.Failf("%v", err)
		}
		return units, nil
	}
	if versionRequired && f.versionFile == "" {
		return nil, cli.Usagef("--version-file or --units is required")
	}
	return []Unit{{VersionFile: f.versionFile, Changelog: f.changelog, Changes: f.dir, TagPrefix: f.tagPrefix}}, nil
}
