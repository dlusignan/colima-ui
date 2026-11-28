// Package c4doc is the C4 architecture page shared by cmd/c4viewer (reads the
// Markdown from disk) and cmd/colima-ui (serves an embedded copy). It owns the
// page, the two handlers and the security headers of both responses. Host and
// Origin checks stay with each program, which wraps these handlers.
package c4doc

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
)

//go:embed index.html
var page string

const docURLPlaceholder = "__DOC_URL__"

// inlineScript matches the page's single inline script (the CDN scripts carry
// a src attribute, so their tags are not a bare <script>).
var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// policy builds the Content-Security-Policy of the page and the document. The
// page needs exactly: two scripts from the jsdelivr CDN (also pinned by SRI),
// its own inline script (allowed by hash, not by 'unsafe-inline'), inline
// styles (its stylesheet and the style attributes mermaid writes into the
// SVG), a fetch of the Markdown from the same origin and data: images.
func policy(scriptHash string) string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'sha256-" + scriptHash + "' https://cdn.jsdelivr.net",
		"style-src 'unsafe-inline'",
		"img-src 'self' data:",
		"connect-src 'self'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'none'",
	}, "; ")
}

func setCommon(w http.ResponseWriter, csp string) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", csp)
}

func methodOK(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

// PageHandler serves the viewer page; the page fetches the Markdown from
// docURL (a path on the same origin).
func PageHandler(docURL string) http.Handler {
	body := strings.ReplaceAll(page, docURLPlaceholder, docURL)
	m := inlineScript.FindStringSubmatch(body)
	if m == nil {
		panic("c4doc: page has no inline script")
	}
	sum := sha256.Sum256([]byte(m[1]))
	csp := policy(base64.StdEncoding.EncodeToString(sum[:]))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !methodOK(w, r) {
			return
		}
		setCommon(w, csp)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(body))
		}
	})
}

// DocHandler serves the Markdown returned by read on every request.
func DocHandler(read func() ([]byte, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !methodOK(w, r) {
			return
		}
		body, err := read()
		if err != nil {
			http.Error(w, "cannot read the document", http.StatusInternalServerError)
			return
		}
		// A document is never script: forbid everything.
		setCommon(w, "default-src 'none'; frame-ancestors 'none'; sandbox")
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}
