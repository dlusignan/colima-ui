// Package colimaui holds files that live at the repository root and must be
// embedded into a binary. go:embed cannot reach a parent folder, so this tiny
// package is the one place that embeds the single C4_Architecture.md.
package colimaui

import _ "embed"

// C4Architecture is the text of C4_Architecture.md.
//
//go:embed C4_Architecture.md
var C4Architecture []byte
