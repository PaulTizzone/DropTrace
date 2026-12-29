// SPDX-License-Identifier: GPL-3.0-or-later

//go:build configurator

package web

import "embed"

// Built with -tags configurator, after configurator/build.sh has made these:
// DropTrace for WebAssembly (compressed) and Go's loader for it, which
// `droptrace configurator --out` needs. About 2.6 MB.

//go:embed configurator-saved/droptrace.wasm.gz configurator-saved/wasm_exec.js
var savedFiles embed.FS

func init() { savedParts = savedFiles }
