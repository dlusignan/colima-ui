// Command c4viewer serves C4_Architecture.md as a rendered page with an
// Export PDF button. It is developer tooling started by `make c4`: it binds to
// the loopback interface only, reads the document from disk on every request
// and serves exactly two paths, the page and the file.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/dlusignan/colima-ui/internal/c4doc"
)

const (
	defaultFile     = "C4_Architecture.md"
	defaultPort     = 8899
	docPath         = "/C4_Architecture.md"
	shutdownTimeout = 3 * time.Second
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("c4viewer", flag.ContinueOnError)
	file := fs.String("file", defaultFile, "Markdown file to serve")
	port := fs.Int("port", defaultPort, "preferred port on 127.0.0.1 (a free one is used if busy)")
	open := fs.Bool("open", true, "open the page in the default browser")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ln, err := listen(*port)
	if err != nil {
		return err
	}
	url := "http://" + ln.Addr().String() + "/"
	fmt.Fprintln(out, url)

	srv := &http.Server{Handler: newHandler(*file), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	if *open {
		openBrowser(url)
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutCtx)
}

// listen binds 127.0.0.1:port and falls back to a free port when it is busy.
func listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err == nil {
		return ln, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

// newHandler serves the shared page at / and the Markdown file at
// /C4_Architecture.md, reading the file on every request.
func newHandler(file string) http.Handler {
	pageH := c4doc.PageHandler(docPath)
	docH := c4doc.DocHandler(func() ([]byte, error) { return os.ReadFile(file) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/":
			pageH.ServeHTTP(w, r)
		case docPath:
			docH.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

// loopbackHost accepts 127.0.0.1, localhost and [::1], with or without a port.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "[::1]"
}

// openBrowser is best effort: failures are ignored. It is macOS only and uses
// os.StartProcess rather than os/exec, because only internal/colima may import
// os/exec (see the guard test there).
func openBrowser(url string) {
	if runtime.GOOS != "darwin" {
		return
	}
	p, err := os.StartProcess("/usr/bin/open", []string{"open", url}, &os.ProcAttr{})
	if err != nil {
		return
	}
	go func() { _, _ = p.Wait() }()
}
