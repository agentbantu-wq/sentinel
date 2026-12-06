// Package sentinel holds repo-root assets embedded into the binary,
// so the command-center UI ships with the server and serves no matter
// which directory the binary is started from.
package sentinel

import _ "embed"

// UIHTML is the command-center page (web/index.html).
//
//go:embed web/index.html
var UIHTML []byte
