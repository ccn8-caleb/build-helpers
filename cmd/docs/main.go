// Command docs serves the build-helpers documentation site:
//
//	go run ./cmd/docs                    # http://localhost:6060
//	go run ./cmd/docs -export _site      # static files for deployment
//
// Hand-written pages are Markdown files under docs/, re-read on every
// request. The command reference is generated from the live Cobra command
// tree (internal/app), so it always matches the code. With -watch (the
// default) the server rebuilds and restarts itself when Go sources change,
// and open pages reload automatically.
package main

import (
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"github.com/ccn8-caleb/build-helpers/internal/app"
)

func main() {
	addr := flag.String("addr", "localhost:6060", "listen address")
	dir := flag.String("dir", "docs", "directory of Markdown pages")
	watch := flag.Bool("watch", true, "rebuild and restart when Go sources change (run from the module root)")
	exportDir := flag.String("export", "", "write the site as static files into this (empty) directory and exit")
	cname := flag.String("cname", "", "with -export: custom domain to write to a CNAME file")
	version := flag.String("asset-version", "", "with -export: cache-busting version for asset URLs (default: build time)")
	flag.Parse()

	if _, err := os.Stat(*dir); err != nil {
		log.Fatalf("docs: %v (run from the repository root, or pass -dir)", err)
	}
	s := newSite(*dir, app.NewRoot("dev"))

	if *exportDir != "" {
		assetVersionOverride = *version
		n, err := s.export(*exportDir, *cname)
		if err != nil {
			log.Fatalf("docs: export: %v", err)
		}
		log.Printf("docs: exported %d pages to %s", n, *exportDir)
		return
	}
	if *watch {
		go newWatcher(".", s).run()
	}

	ln, err := listen(*addr)
	if err != nil {
		log.Fatalf("docs: %v", err)
	}
	log.Printf("docs: serving on http://%s (Ctrl-C to stop)", ln.Addr())
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.Serve(ln))
}

// listen retries briefly on "address in use", which can happen for a
// moment right after the watcher restarts the server.
func listen(addr string) (net.Listener, error) {
	var err error
	for i := 0; i < 30; i++ {
		var ln net.Listener
		if ln, err = net.Listen("tcp", addr); err == nil {
			return ln, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, err
}
