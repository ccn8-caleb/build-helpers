package main

import (
	"fmt"
	"hash/fnv"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// watcher polls the module's Go sources and embedded files. On a change it rebuilds the docs
// server and execs the new binary in place (same args, same port), so the
// generated command reference always reflects the current code. If the
// build fails, the old server keeps running and every page shows the
// compiler output until the code builds again.
type watcher struct {
	root string
	site *site
}

// newWatcher returns a watcher for the module at root that reports build
// errors to s.
func newWatcher(root string, s *site) *watcher {
	return &watcher{root: root, site: s}
}

// run watches until the process ends, checking the sources once a second. It
// returns at once when root isn't the module root.
func (w *watcher) run() {
	if _, err := os.Stat(filepath.Join(w.root, "go.mod")); err != nil {
		log.Printf("docs: no go.mod in %s; watching disabled (run from the module root)", w.root)
		return
	}
	cleanOldBinaries()
	// Compare against the sources this binary was built from (passed on by
	// the previous process), not a fresh scan: an edit made while the
	// rebuild was running must still trigger another rebuild.
	last := os.Getenv(fingerprintEnv)
	if last == "" {
		last = goFingerprint(w.root)
	}
	for range time.Tick(time.Second) {
		fp := goFingerprint(w.root)
		if fp == last {
			continue
		}
		last = fp
		log.Print("docs: Go sources changed; rebuilding")
		bin, err := rebuild(w.root)
		if err != nil {
			log.Printf("docs: build failed; still serving the previous version\n%s", err)
			w.site.setBuildErr(err.Error())
			continue
		}
		w.site.setBuildErr("")
		log.Print("docs: restarting with the new build")
		env := append(withoutEnv(os.Environ(), fingerprintEnv), fingerprintEnv+"="+fp)
		if err := syscall.Exec(bin, append([]string{bin}, os.Args[1:]...), env); err != nil {
			log.Printf("docs: restart failed: %v", err)
		}
	}
}

// fingerprintEnv carries the source fingerprint across a restart.
const fingerprintEnv = "BUILD_HELPERS_DOCS_FINGERPRINT"

// withoutEnv returns env without the variable key.
func withoutEnv(env []string, key string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// watchedExt lists the file types compiled into the binaries: Go sources
// and embedded assets (layout, stylesheet, icons, fonts).
var watchedExt = map[string]bool{".go": true, ".html": true, ".css": true, ".svg": true, ".woff2": true}

// goFingerprint hashes the names, sizes and mtimes of everything compiled
// into the binaries (see watchedExt) plus go.mod and go.sum. Hidden
// directories, bin/ and docs/ (read live) are skipped.
func goFingerprint(root string) string {
	h := fnv.New64a()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			// Only the top-level docs/ and bin/: cmd/docs must still be watched.
			top := filepath.Dir(p) == filepath.Clean(root)
			if p != root && (strings.HasPrefix(name, ".") || (top && (name == "bin" || name == "docs"))) {
				return filepath.SkipDir
			}
			return nil
		}
		if watchedExt[filepath.Ext(name)] || name == "go.mod" || name == "go.sum" {
			if fi, err := d.Info(); err == nil {
				fmt.Fprint(h, p, fi.Size(), fi.ModTime().UnixNano())
			}
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum64())
}

// binDir is where rebuilt servers go: the user's cache directory, or the
// temporary one when there is none.
func binDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "build-helpers-docs")
}

// rebuild compiles ./cmd/docs to a fresh path (never overwriting the
// running binary) and returns it, or the compiler output as the error.
func rebuild(root string) (string, error) {
	dir := binDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	bin := filepath.Join(dir, fmt.Sprintf("docs-%d", time.Now().UnixNano()))
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/docs")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build ./cmd/docs: %v\n%s", err, out)
	}
	return bin, nil
}

// cleanOldBinaries removes earlier rebuilds, keeping the running one.
func cleanOldBinaries() {
	self, _ := os.Executable()
	matches, _ := filepath.Glob(filepath.Join(binDir(), "docs-*"))
	for _, m := range matches {
		if m != self {
			_ = os.Remove(m)
		}
	}
}
