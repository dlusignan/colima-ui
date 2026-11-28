package c4doc

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func get(h http.Handler, method string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, "/x", nil))
	return rec
}

func TestPageHasSRIAndPrintCSS(t *testing.T) {
	for _, s := range []string{"marked@12.0.2", "mermaid@10.9.1", "@media print", "A4 landscape", "colgroup"} {
		if !strings.Contains(page, s) {
			t.Errorf("page missing %q", s)
		}
	}
	if n := strings.Count(page, `integrity="sha384-`); n != 2 {
		t.Errorf("integrity attrs: %d", n)
	}
	if n := strings.Count(page, `crossorigin="anonymous"`); n != 2 {
		t.Errorf("crossorigin attrs: %d", n)
	}
}

func TestPageUsesDocURL(t *testing.T) {
	rec := get(PageHandler("/docs/c4/C4_Architecture.md"), http.MethodGet)
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, "fetch('/docs/c4/C4_Architecture.md'") || strings.Contains(b, docURLPlaceholder) {
		t.Fatalf("code %d, doc url not substituted", rec.Code)
	}
}

// The page may load only what it uses today. Anything wider fails this test.
func TestPageCSPIsExactlyWhatThePageNeeds(t *testing.T) {
	h := PageHandler("/d.md")
	rec := get(h, http.MethodGet)
	body := rec.Body.String()
	csp := rec.Header().Get("Content-Security-Policy")

	m := inlineScript.FindStringSubmatch(body)
	sum := sha256.Sum256([]byte(m[1]))
	want := map[string]string{
		"default-src":     "'none'",
		"script-src":      "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "' https://cdn.jsdelivr.net",
		"style-src":       "'unsafe-inline'",
		"img-src":         "'self' data:",
		"connect-src":     "'self'",
		"object-src":      "'none'",
		"base-uri":        "'none'",
		"form-action":     "'none'",
		"frame-ancestors": "'none'",
	}
	got := map[string]string{}
	for _, d := range strings.Split(csp, "; ") {
		name, val, _ := strings.Cut(d, " ")
		got[name] = val
	}
	if len(got) != len(want) {
		t.Fatalf("directives %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if strings.Contains(got["script-src"], "unsafe-inline") || strings.Contains(got["script-src"], "unsafe-eval") || strings.Contains(csp, "*") {
		t.Errorf("script policy too wide: %s", csp)
	}
	// Every external script and every host the page names is the pinned CDN.
	for _, u := range regexp.MustCompile(`https?://[^/"'\s)]+`).FindAllString(body, -1) {
		if u != "https://cdn.jsdelivr.net" && !strings.Contains(u, "w3.org") {
			t.Errorf("page references %s", u)
		}
	}
	if n := len(inlineScript.FindAllString(body, -1)); n != 1 {
		t.Errorf("inline scripts: %d, the hash covers exactly one", n)
	}
}

func TestHeadersOnBothResponses(t *testing.T) {
	for name, h := range map[string]http.Handler{
		"page": PageHandler("/d.md"),
		"doc":  DocHandler(func() ([]byte, error) { return []byte("# x"), nil }),
	} {
		rec := get(h, http.MethodGet)
		for k, v := range map[string]string{
			"X-Content-Type-Options": "nosniff",
			"Referrer-Policy":        "no-referrer",
			"Cache-Control":          "no-store",
		} {
			if rec.Header().Get(k) != v {
				t.Errorf("%s %s = %q", name, k, rec.Header().Get(k))
			}
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no CSP", name)
		}
	}
}

func TestDocHandler(t *testing.T) {
	h := DocHandler(func() ([]byte, error) { return []byte("# x"), nil })
	rec := get(h, http.MethodGet)
	if rec.Code != 200 || rec.Body.String() != "# x" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("%d %q %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	if rec := get(h, http.MethodHead); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD %d %d", rec.Code, rec.Body.Len())
	}
	bad := DocHandler(func() ([]byte, error) { return nil, errors.New("/secret/path") })
	if rec := get(bad, http.MethodGet); rec.Code != 500 || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("error %d %q", rec.Code, rec.Body.String())
	}
}

func TestMethodsRefused(t *testing.T) {
	for _, h := range []http.Handler{PageHandler("/d.md"), DocHandler(func() ([]byte, error) { return nil, nil })} {
		for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions} {
			rec := get(h, m)
			if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("%s: %d", m, rec.Code)
			}
		}
	}
}
