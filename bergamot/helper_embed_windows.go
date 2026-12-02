//go:build embedhelper && windows

package bergamot

import _ "embed"

// embeddedHelper is the meronpan-bergamot helper built into release binaries
// (scripts/build-desktop.ts stages it in helperbin/ and adds the embedhelper
// tag), so a single-file install or update always carries a matching engine.
//
//go:embed helperbin/meronpan-bergamot.exe
var embeddedHelper []byte
