package httpapi

import "net/http"

// HandlerOption adds routes to the handler NewHandler builds.
type HandlerOption func(*http.ServeMux)

// Paths of the architecture document routes. They sit outside /api, need no
// token (the page is a document, like the UI assets) and pass the Host and
// Origin guard like every route.
const (
	docsC4Path  = "/docs/c4"
	docsC4Dir   = "/docs/c4/"
	docsC4MDURL = "/docs/c4/C4_Architecture.md"
)

// WithC4Docs serves the C4 architecture page and its Markdown. page answers
// /docs/c4 and /docs/c4/; doc answers /docs/c4/C4_Architecture.md. Both
// handlers own their method check and security headers. Every other path
// under /docs is a 404, so the "/" static handler (and its index.html
// fallback) never shadows or extends the document routes. These are exact
// patterns: only the three paths above are served.
func WithC4Docs(page, doc http.Handler) HandlerOption {
	return func(mux *http.ServeMux) {
		mux.Handle(docsC4Path, page)
		mux.Handle(docsC4Dir+"{$}", page)
		mux.Handle(docsC4MDURL, doc)
		mux.HandleFunc("/docs/", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusNotFound, "not_found")
		})
	}
}

// C4DocURL is the path the page fetches the Markdown from.
const C4DocURL = docsC4MDURL
