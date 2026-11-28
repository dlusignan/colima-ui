package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func do(t *testing.T, h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPageServed(t *testing.T) {
	h := newHandler(filepath.Join(t.TempDir(), "x.md"))
	rec := do(t, h, http.MethodGet, "/", "127.0.0.1:8899")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Export PDF") {
		t.Fatalf("code %d body %q", rec.Code, rec.Body.String())
	}
}

func TestDocReadFreshEachRequest(t *testing.T) {
	f := filepath.Join(t.TempDir(), "doc.md")
	h := newHandler(f)
	for _, want := range []string{"# one", "# two"} {
		if err := os.WriteFile(f, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := do(t, h, http.MethodGet, docPath, "localhost:8899")
		if rec.Code != 200 || rec.Body.String() != want {
			t.Fatalf("got %d %q, want %q", rec.Code, rec.Body.String(), want)
		}
	}
}

func TestMissingFile(t *testing.T) {
	h := newHandler(filepath.Join(t.TempDir(), "nope.md"))
	if rec := do(t, h, http.MethodGet, docPath, "127.0.0.1:1"); rec.Code != 500 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestOtherPaths404(t *testing.T) {
	h := newHandler("x")
	for _, p := range []string{"/index.html", "/etc/passwd", "/C4_Architecture.md/", "/api"} {
		if rec := do(t, h, http.MethodGet, p, "127.0.0.1:1"); rec.Code != 404 {
			t.Errorf("%s: code %d", p, rec.Code)
		}
	}
}

func TestMethods(t *testing.T) {
	h := newHandler("x")
	if rec := do(t, h, http.MethodPost, "/", "127.0.0.1:1"); rec.Code != 405 {
		t.Errorf("POST code %d", rec.Code)
	}
	if rec := do(t, h, http.MethodHead, "/", "127.0.0.1:1"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD code %d len %d", rec.Code, rec.Body.Len())
	}
}

func TestNonLoopbackHostRefused(t *testing.T) {
	h := newHandler("x")
	for _, host := range []string{"evil.example", "evil.example:8899", "192.168.1.5:8899", "127.0.0.1.evil.example"} {
		if rec := do(t, h, http.MethodGet, "/", host); rec.Code != 403 {
			t.Errorf("%s: code %d", host, rec.Code)
		}
	}
}

func TestListenFallsBackWhenBusy(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	ln, err := listen(port)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := ln.Addr().(*net.TCPAddr)
	if got.Port == port || !got.IP.IsLoopback() {
		t.Fatalf("got %s, busy port %s", got, strconv.Itoa(port))
	}
}

func TestPageHasSRIAndPrintCSS(t *testing.T) {
	p := string(page)
	for _, s := range []string{"marked@12.0.2", "mermaid@10.9.1", "@media print", "A4 landscape", "colgroup"} {
		if !strings.Contains(p, s) {
			t.Errorf("page missing %q", s)
		}
	}
	if n := strings.Count(p, `integrity="sha384-`); n != 2 {
		t.Errorf("integrity attrs: %d", n)
	}
	if n := strings.Count(p, `crossorigin="anonymous"`); n != 2 {
		t.Errorf("crossorigin attrs: %d", n)
	}
}
