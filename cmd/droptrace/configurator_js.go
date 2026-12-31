// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js && !webviewer

package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The Configurator's WebAssembly: dtConf.call(what, JSON) gives JSON back,
// answered by config.ConfCall as it is for `droptrace configurator`.
func main() {
	js.Global().Set("dtConf", js.ValueOf(map[string]any{
		"call": js.FuncOf(func(_ js.Value, a []js.Value) any {
			if len(a) < 2 {
				return `{"error":"nothing was asked"}`
			}
			b, err := json.Marshal(config.ConfCall(a[0].String(), []byte(a[1].String())))
			if err != nil {
				b, _ = json.Marshal(map[string]string{"error": err.Error()})
			}
			return string(b)
		}),
		"version": about.Version,
	}))
	if ready := js.Global().Get("dtConfReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {} // keep answering
}
