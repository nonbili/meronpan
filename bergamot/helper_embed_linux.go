//go:build embedhelper && linux && !android

package bergamot

import _ "embed"

// embeddedHelper is the meronpan-bergamot helper built into release binaries
// (scripts/build-desktop.ts stages it in helperbin/ and adds the embedhelper
// tag), so a single-file install or update always carries a matching engine.
//
//go:embed helperbin/meronpan-bergamot
var embeddedHelper []byte
