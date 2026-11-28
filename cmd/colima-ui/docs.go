package main

import (
	colimaui "github.com/dlusignan/colima-ui"
	"github.com/dlusignan/colima-ui/internal/c4doc"
	"github.com/dlusignan/colima-ui/internal/httpapi"
)

// c4Docs serves the architecture page at /docs/c4 with the Markdown embedded
// in the binary (the repository's single C4_Architecture.md).
func c4Docs() httpapi.HandlerOption {
	return httpapi.WithC4Docs(
		c4doc.PageHandler(httpapi.C4DocURL),
		c4doc.DocHandler(func() ([]byte, error) { return colimaui.C4Architecture, nil }),
	)
}
