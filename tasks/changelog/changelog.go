// Package changelog holds bh changelog: release notes written as change
// files, one per pull request, and turned into a version and a
// CHANGELOG.md entry when a release is prepared.
//
// Contributors never edit the version or the changelog itself, so pull
// requests don't conflict over them. Each adds a file under changes/ with
// its lines in Keep a Changelog sections ([ParseFragment]). At release,
// [NextVersion] works out the version and [Insert] adds the entry, or
// grows it when the version isn't released yet.
package changelog

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// Command returns the `bh changelog` command group.
func Command() *cobra.Command {
	return cli.Group("changelog", "Change files per pull request, merged into the version and CHANGELOG.md at release", nil,
		checkCmd(),
		releaseCmd(),
		tagCmd(),
	)
}

// Sections are the headings a change file may use, in the order a
// changelog entry lists them (Keep a Changelog's order).
var Sections = []string{"Added", "Changed", "Deprecated", "Removed", "Fixed", "Security"}

// Fragment is a parsed change file: its items under each section. An item
// keeps its continuation lines.
type Fragment map[string][]string

// ParseFragment reads a change file. It must hold one or more of the
// [Sections] as "### Name" headings, each with list items ("- ..."), and
// nothing before the first heading.
func ParseFragment(text string) (Fragment, error) {
	f := Fragment{}
	section := ""
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#"):
			name, ok := strings.CutPrefix(trimmed, "### ")
			if !ok || !slices.Contains(Sections, strings.TrimSpace(name)) {
				return nil, fmt.Errorf("line %d: %q: headings must be ### followed by one of %s", i+1, trimmed, strings.Join(Sections, ", "))
			}
			section = strings.TrimSpace(name)
		case trimmed == "":
		case section == "":
			return nil, fmt.Errorf("line %d: text before the first heading; put it under ### %s", i+1, strings.Join(Sections, ", ### "))
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
			f[section] = append(f[section], "- "+strings.TrimSpace(line[2:]))
		default:
			items := f[section]
			if len(items) == 0 {
				return nil, fmt.Errorf("line %d: under ### %s, start each change with \"- \"", i+1, section)
			}
			items[len(items)-1] += "\n  " + trimmed
		}
	}
	if len(f) == 0 {
		return nil, fmt.Errorf("no changes: add a ### heading (%s) with list items", strings.Join(Sections, ", "))
	}
	return f, nil
}

// Maintenance is the entry's change for a release with no change files,
// made with --allow-empty: work users don't see, such as CI or upkeep.
var Maintenance = Fragment{"Changed": {"- **Maintenance release.** No user-facing changes: build, CI or upkeep only."}}

// Merge adds other's items to f, after f's own.
func (f Fragment) Merge(other Fragment) {
	for s, items := range other {
		f[s] = append(f[s], items...)
	}
}

// Markdown renders the sections in [Sections] order, ending in one newline.
func (f Fragment) Markdown() string {
	var b strings.Builder
	for _, s := range Sections {
		if len(f[s]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", s, strings.Join(f[s], "\n"))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ReadFragments parses every .md file in dir except README.md, sorted by
// name, and returns them merged with the files they came from. A missing
// dir has no fragments.
func ReadFragments(dir string) (Fragment, []string, error) {
	paths, err := fragmentFiles(dir)
	if err != nil {
		return nil, nil, err
	}
	all := Fragment{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, nil, err
		}
		f, err := ParseFragment(string(data))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", p, err)
		}
		all.Merge(f)
	}
	return all, paths, nil
}

// fragmentFiles lists the change files directly in dir, sorted by name so
// that every run merges them in the same order. A missing dir has none.
func fragmentFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if !e.IsDir() && isFragment(e.Name()) {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// isFragment reports whether a file name is a change file's: any .md except
// README.md, which explains the format.
func isFragment(name string) bool {
	return strings.HasSuffix(name, ".md") && !strings.EqualFold(name, "README.md")
}

// versionPatterns find the version in the version files bh knows: a Go
// `const Version = "x.y.z"`, a JavaScript `export const APP_VERSION = 'x.y.z';`,
// and a file holding only the version (a VERSION file).
var versionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^(\s*const Version\s*=\s*")(\d+\.\d+\.\d+)(")`),
	regexp.MustCompile(`(?m)^(export const APP_VERSION\s*=\s*['"])(\d+\.\d+\.\d+)(['"])`),
	regexp.MustCompile(`\A(\s*)(\d+\.\d+\.\d+)(\s*)\z`),
}

// ReadVersion returns the version in a version file's source.
func ReadVersion(src string) (string, error) {
	for _, re := range versionPatterns {
		if m := re.FindAllStringSubmatch(src, -1); len(m) == 1 {
			return m[0][2], nil
		}
	}
	return "", fmt.Errorf(`no single version found: want const Version = "x.y.z" (Go), export const APP_VERSION = 'x.y.z'; (JavaScript), or only x.y.z`)
}

// SetVersion returns the version file's source with its version replaced.
func SetVersion(src, version string) (string, error) {
	if _, err := ReadVersion(src); err != nil {
		return "", err
	}
	for _, re := range versionPatterns {
		if len(re.FindAllString(src, -1)) == 1 {
			return re.ReplaceAllString(src, "${1}"+version+"${3}"), nil
		}
	}
	return src, nil
}

// NextVersion bumps the patch number of x.y.z, or with minor the minor
// number (x.y+1.0): the concatn8 numbering, where a minor bump is a
// milestone called out on purpose.
func NextVersion(current string, minor bool) (string, error) {
	parts := strings.Split(current, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("version %q isn't x.y.z", current)
	}
	n := make([]int, 3)
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return "", fmt.Errorf("version %q isn't x.y.z", current)
		}
		n[i] = v
	}
	if minor {
		return fmt.Sprintf("%d.%d.0", n[0], n[1]+1), nil
	}
	return fmt.Sprintf("%d.%d.%d", n[0], n[1], n[2]+1), nil
}

// entryHeading matches a changelog entry's heading, capturing its version.
var entryHeading = regexp.MustCompile(`(?m)^## \[(\d+\.\d+\.\d+)\]`)

// Entry is a changelog entry to write.
type Entry struct {
	Version, Date, Title string
	Summary              string // optional paragraph under the heading
	Changes              Fragment
}

// Insert returns the changelog with e added above the newest entry (or at
// the end when there's none). When the changelog already has an entry for
// e.Version, e.Changes are added to that entry's sections instead, and its
// heading and summary are kept: the version isn't released yet and the
// entry is growing.
func Insert(changelog string, e Entry) (string, error) {
	for _, loc := range entryHeading.FindAllStringSubmatchIndex(changelog, -1) {
		if changelog[loc[2]:loc[3]] == e.Version {
			return grow(changelog, loc[0], e.Changes)
		}
	}
	entry := fmt.Sprintf("## [%s] — %s — %s\n\n", e.Version, e.Date, e.Title)
	if s := strings.TrimSpace(e.Summary); s != "" {
		entry += s + "\n\n"
	}
	entry += e.Changes.Markdown()
	if loc := entryHeading.FindStringIndex(changelog); loc != nil {
		return changelog[:loc[0]] + entry + "\n" + changelog[loc[0]:], nil
	}
	if changelog != "" && !strings.HasSuffix(changelog, "\n\n") {
		changelog = strings.TrimRight(changelog, "\n") + "\n\n"
	}
	return changelog + entry, nil
}

// grow adds changes to the entry starting at start.
func grow(changelog string, start int, changes Fragment) (string, error) {
	end := len(changelog)
	if next := entryHeading.FindStringIndex(changelog[start+1:]); next != nil {
		end = start + 1 + next[0]
	}
	entry := changelog[start:end]
	head := entry
	body := ""
	if i := strings.Index(entry, "\n### "); i >= 0 {
		head, body = entry[:i+1], entry[i+1:]
	}
	existing := Fragment{}
	if strings.TrimSpace(body) != "" {
		var err error
		if existing, err = ParseFragment(body); err != nil {
			return "", fmt.Errorf("the unreleased entry's sections: %w", err)
		}
	}
	existing.Merge(changes)
	grown := strings.TrimRight(head, "\n") + "\n\n" + existing.Markdown()
	rest := changelog[end:]
	if rest != "" {
		grown += "\n"
	}
	return changelog[:start] + grown + rest, nil
}

// releasePrefix matches "Release: ", "Release 0.1.2: " and the like at the
// start of a pull request title.
var releasePrefix = regexp.MustCompile(`(?i)^release(\s+v?\d+\.\d+\.\d+)?\s*[:—–-]\s*`)

// Title turns a release pull request's title into a changelog title by
// dropping a leading "Release:" or "Release x.y.z:" and capitalising what's
// left.
func Title(prTitle string) string {
	t := strings.TrimSpace(releasePrefix.ReplaceAllString(strings.TrimSpace(prTitle), ""))
	r, size := utf8.DecodeRuneInString(t)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + t[size:]
}
