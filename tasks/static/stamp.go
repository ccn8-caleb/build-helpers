package static

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
)

// StampOptions controls Stamp. The zero value of each field except Build
// falls back to the default shown on its flag.
type StampOptions struct {
	Build       string    // usually the commit, e.g. the first 12 characters of $GITHUB_SHA
	VersionFile string    // relative to the site, holds APP_VERSION, BUILD and BUILD_DATE
	Exclude     []string  // site-relative directories or files left out of the precache
	VersionExts []string  // extensions whose precache URLs get ?v=<build>
	Now         time.Time // the build date; time.Now() when zero
}

// StampResult reports what Stamp did.
type StampResult struct {
	AppVersion string
	References int // ?v=<build> occurrences across the site
	Precached  int // files in the service worker's precache list
}

// stampCmd is `bh static stamp`; [Stamp] does the work.
func stampCmd() *cobra.Command {
	var opts StampOptions
	cmd := &cobra.Command{
		Use:   "stamp SITE_DIR BUILD",
		Short: "Prepare a copy of a static PWA for deployment (versioned URLs, build stamp, precache)",
		Long: "Rewrites SITE_DIR in place, so run it on CI's copy, never the working tree:\n\n" +
			"1. Every CSS/JS reference in the root HTML pages, the web manifest link, and every\n" +
			"   relative ES module import under js/ gets ?v=BUILD, so a CDN or browser never mixes\n" +
			"   files from two deploys.\n" +
			"2. BUILD and today's date go into the version file, and every page gets\n" +
			"   <meta name=\"app-version\" content=\"APP_VERSION+BUILD\">.\n" +
			"3. sw.js gets VERSION = BUILD and the PRECACHE list of every file in the site.\n\n" +
			"Fails if any rewrite didn't apply, so a half-stamped site never ships.",
		Example: "  bh static stamp site \"${GITHUB_SHA::12}\"\n" +
			"  bh static stamp site \"${GITHUB_SHA::12}\" --exclude dict --exclude kuromoji\n" +
			"  bh static stamp site \"${GITHUB_SHA::12}\" --version-ext js,css,webmanifest,json",
		Args:              cli.Args(cobra.ExactArgs(2)),
		ValidArgsFunction: completeSiteDir,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Build = args[1]
			res, err := Stamp(args[0], opts)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "stamped %s+%s: %d versioned references, %d files precached\n",
				res.AppVersion, opts.Build, res.References, res.Precached)
			return nil
		},
	}
	cmd.Flags().StringVar(&opts.VersionFile, "version-file", "js/core/version.js", "file under SITE_DIR holding APP_VERSION, BUILD and BUILD_DATE")
	cmd.Flags().StringArrayVarP(&opts.Exclude, "exclude", "x", nil, "directory or file under SITE_DIR to leave out of the precache (repeatable)")
	cmd.Flags().StringSliceVar(&opts.VersionExts, "version-ext", []string{"js", "css", "webmanifest"}, "extensions whose precache URLs get ?v=BUILD")
	return cmd
}

// completeSiteDir completes SITE_DIR with directories, and BUILD with
// nothing.
func completeSiteDir(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 0 {
		return nil, cobra.ShellCompDirectiveFilterDirs
	}
	return nil, cobra.ShellCompDirectiveNoFileComp
}

// What Stamp looks for. The placeholders (BUILD = 'dev', PRECACHE = []) only
// match an unstamped copy, so stamping the same copy twice fails.
var (
	// buildRe is what BUILD may be: safe in a URL and in the files it's
	// written to.
	buildRe = regexp.MustCompile(`^[0-9A-Za-z._-]+$`)
	// pageAssetRe matches a page's href or src of a CSS or JavaScript file
	// with no query yet.
	pageAssetRe = regexp.MustCompile(`((?:href|src)=")((?:css|js)/[^"?]+\.(?:css|js))"`)
	// manifestRe matches a page's link to the web manifest.
	manifestRe = regexp.MustCompile(`href="(manifest\.webmanifest)"`)
	// importRe matches a relative ES module import, static, dynamic or
	// re-exported, with no query yet.
	importRe = regexp.MustCompile(`((?:from|import)\s*\(?\s*)(['"])(\.\.?/[^'"?]+\.js)(['"])`)
	// appVersionRe captures the version file's APP_VERSION.
	appVersionRe = regexp.MustCompile(`(?m)^export const APP_VERSION = ['"]([^'"]+)['"];`)
	// buildLineRe and buildDateRe match the version file's two lines to
	// stamp, still holding their placeholders.
	buildLineRe = regexp.MustCompile(`(?m)^export const BUILD = (['"])dev['"];`)
	buildDateRe = regexp.MustCompile(`(?m)^export const BUILD_DATE = (['"])['"];`)
	// charsetRe matches a page's charset line and captures its indentation:
	// the app-version meta goes after it.
	charsetRe = regexp.MustCompile(`(?mi)^([ \t]*)<meta charset="?utf-8"?\s*/?>[ \t]*$`)
	// swVersionRe and swPrecacheRe match sw.js's two lines to stamp, still
	// holding their placeholders.
	swVersionRe  = regexp.MustCompile(`(?m)^const VERSION = (['"])dev['"];`)
	swPrecacheRe = regexp.MustCompile(`(?m)^const PRECACHE = \[\];`)
)

// Stamp prepares dir for deployment. See stampCmd's help for what it changes.
func Stamp(dir string, o StampOptions) (StampResult, error) {
	var res StampResult
	if !buildRe.MatchString(o.Build) {
		return res, cli.Usagef("BUILD %q: use letters, digits, '.', '_' or '-' (usually the commit hash)", o.Build)
	}
	if o.VersionFile == "" {
		o.VersionFile = "js/core/version.js"
	}
	if o.VersionExts == nil {
		o.VersionExts = []string{"js", "css", "webmanifest"}
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return res, cli.Usagef("SITE_DIR %s is not a directory", dir)
	}
	v := "?v=" + o.Build

	// 1. Versioned asset URLs.
	pages, err := filepath.Glob(filepath.Join(dir, "*.html"))
	if err != nil {
		return res, err
	}
	if len(pages) == 0 {
		return res, cli.Failf("no .html pages in %s", dir)
	}
	for _, p := range pages {
		if err := rewrite(p, func(s string) (string, error) {
			s = pageAssetRe.ReplaceAllString(s, `${1}${2}`+v+`"`)
			s = manifestRe.ReplaceAllString(s, `href="${1}`+v+`"`)
			return s, nil
		}); err != nil {
			return res, err
		}
	}
	jsDir := filepath.Join(dir, "js")
	var unversioned []string
	if _, err := os.Stat(jsDir); err == nil {
		err := filepath.WalkDir(jsDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") {
				return err
			}
			return rewrite(p, func(s string) (string, error) {
				return importRe.ReplaceAllString(s, `${1}${2}${3}`+v+`${4}`), nil
			})
		})
		if err != nil {
			return res, err
		}
		unversioned, err = grep(jsDir, ".js", importRe)
		if err != nil {
			return res, err
		}
	}
	for _, p := range pages {
		b, _ := os.ReadFile(p)
		for _, m := range pageAssetRe.FindAllString(string(b), -1) {
			unversioned = append(unversioned, rel(dir, p)+": "+m)
		}
	}
	if len(unversioned) > 0 {
		return res, cli.Failf("unversioned imports or page assets remain:\n  %s", strings.Join(unversioned, "\n  "))
	}

	// 2. Build stamp.
	vf := filepath.Join(dir, filepath.FromSlash(o.VersionFile))
	src, err := os.ReadFile(vf)
	if err != nil {
		return res, cli.Failf("version file: %v", err)
	}
	m := appVersionRe.FindSubmatch(src)
	if m == nil {
		return res, cli.Failf("APP_VERSION not found in %s", o.VersionFile)
	}
	res.AppVersion = string(m[1])
	date := o.Now.UTC().Format("2006-01-02")
	if err := rewrite(vf, func(s string) (string, error) {
		if !buildLineRe.MatchString(s) {
			return "", cli.Failf("%s has no \"export const BUILD = 'dev';\" line to stamp", o.VersionFile)
		}
		s = buildLineRe.ReplaceAllString(s, "export const BUILD = ${1}"+o.Build+"${1};")
		s = buildDateRe.ReplaceAllString(s, "export const BUILD_DATE = ${1}"+date+"${1};")
		return s, nil
	}); err != nil {
		return res, err
	}
	meta := fmt.Sprintf(`<meta name="app-version" content="%s+%s">`, res.AppVersion, o.Build)
	for _, p := range pages {
		if err := rewrite(p, func(s string) (string, error) {
			loc := charsetRe.FindStringSubmatchIndex(s)
			if loc == nil {
				return "", cli.Failf("%s has no <meta charset=\"UTF-8\"> line to put the app-version meta after", rel(dir, p))
			}
			indent := s[loc[2]:loc[3]]
			return s[:loc[1]] + "\n" + indent + meta + s[loc[1]:], nil
		}); err != nil {
			return res, err
		}
	}

	// 3. Service worker.
	files, err := precacheList(dir, o.Exclude, o.VersionExts, v)
	if err != nil {
		return res, err
	}
	res.Precached = len(files)
	var list bytes.Buffer
	enc := json.NewEncoder(&list)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(files); err != nil {
		return res, err
	}
	sw := filepath.Join(dir, "sw.js")
	if err := rewrite(sw, func(s string) (string, error) {
		if !swVersionRe.MatchString(s) || !swPrecacheRe.MatchString(s) {
			return "", cli.Failf("sw.js needs \"const VERSION = 'dev';\" and \"const PRECACHE = [];\" lines to stamp")
		}
		s = swVersionRe.ReplaceAllString(s, "const VERSION = ${1}"+o.Build+"${1};")
		return swPrecacheRe.ReplaceAllLiteralString(s, "const PRECACHE = "+strings.TrimSpace(list.String())+";"), nil
	}); err != nil {
		return res, err
	}

	res.References, err = countRefs(dir, v)
	return res, err
}

// precacheList is every file under dir except sw.js, CNAME and the excluded
// paths, site-relative and sorted, with ?v= on the versioned extensions.
func precacheList(dir string, exclude, exts []string, v string) ([]string, error) {
	skip := map[string]bool{}
	for _, e := range exclude {
		skip[strings.Trim(filepath.ToSlash(filepath.Clean(e)), "/")] = true
	}
	ext := map[string]bool{}
	for _, e := range exts {
		ext["."+strings.TrimPrefix(strings.TrimSpace(e), ".")] = true
	}
	files := []string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r := rel(dir, p)
		if r == "." {
			return nil
		}
		if skip[r] {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || r == "sw.js" || r == "CNAME" {
			return nil
		}
		if ext[filepath.Ext(r)] {
			r += v
		}
		files = append(files, r)
		return nil
	})
	sort.Strings(files)
	return files, err
}

// rewrite replaces a file's contents with what fn returns for them. The file
// isn't touched when fn fails or changes nothing.
func rewrite(path string, fn func(string) (string, error)) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := fn(string(b))
	if err != nil {
		return err
	}
	if out == string(b) {
		return nil
	}
	return os.WriteFile(path, []byte(out), 0o644)
}

// grep lists the lines under dir (files ending in suffix) where re matches a
// reference that has no ?v=.
func grep(dir, suffix string, re *regexp.Regexp) ([]string, error) {
	var hits []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, suffix) {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				if !strings.Contains(m[3], "?") {
					hits = append(hits, fmt.Sprintf("%s:%d: %s", p, i+1, strings.TrimSpace(line)))
				}
			}
		}
		return nil
	})
	return hits, err
}

// countRefs counts how often v appears in the site's HTML, JavaScript, CSS
// and manifest files.
func countRefs(dir, v string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch filepath.Ext(p) {
		case ".html", ".js", ".css", ".webmanifest":
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			n += strings.Count(string(b), v)
		}
		return nil
	})
	return n, err
}

// rel is p relative to dir with forward slashes, as a site path.
func rel(dir, p string) string {
	r, err := filepath.Rel(dir, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(r)
}
