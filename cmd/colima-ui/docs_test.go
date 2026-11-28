package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	colimaui "github.com/dlusignan/colima-ui"
	"github.com/dlusignan/colima-ui/internal/httpapi"
)

func TestEmbeddedC4EqualsFileOnDisk(t *testing.T) {
	disk, err := os.ReadFile(filepath.Join("..", "..", "C4_Architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(disk) == 0 || !bytes.Equal(colimaui.C4Architecture, disk) {
		t.Fatal("embedded C4_Architecture.md differs from the file on disk")
	}
}

func TestC4DocsWired(t *testing.T) {
	ui := fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}
	h := httpapi.NewHandler(8787, "tok", http.NotFoundHandler(), ui, c4Docs())
	do := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", target, nil)
		req.Host = "127.0.0.1:8787"
		req.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("/docs/c4"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Export PDF") ||
		!strings.Contains(rec.Body.String(), "fetch('"+httpapi.C4DocURL+"'") {
		t.Fatalf("page: %d", rec.Code)
	}
	if rec := do(httpapi.C4DocURL); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), colimaui.C4Architecture) {
		t.Fatalf("doc: %d", rec.Code)
	}
}
