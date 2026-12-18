// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js

package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

var confCurrent *config.ConfSession

func main() {
	confCurrent, _ = config.ConfLoad(nil)
	reply := func(v any) any {
		b, err := json.Marshal(v)
		if err != nil {
			b, _ = json.Marshal(map[string]string{"error": err.Error()})
		}
		return string(b)
	}
	values := func(arg js.Value) map[string]string {
		m := map[string]string{}
		_ = json.Unmarshal([]byte(arg.String()), &m)
		return m
	}
	api := map[string]any{
		// load(files): files is {"droptrace.conf": "text", ...}, or {}.
		"load": js.FuncOf(func(_ js.Value, a []js.Value) any {
			files := map[string]string{}
			if len(a) < 1 || json.Unmarshal([]byte(a[0].String()), &files) != nil {
				return reply(map[string]string{"error": "couldn't read the files"})
			}
			s, err := config.ConfLoad(files)
			if err != nil {
				return reply(map[string]string{"error": err.Error()})
			}
			confCurrent = s
			return reply(s.Payload())
		}),
		// check(values): the settings page's live check.
		"check": js.FuncOf(func(_ js.Value, a []js.Value) any {
			v := values(a[0])
			errs := confCurrent.Check(v)
			return reply(map[string]any{"ok": len(errs) == 0, "errors": errs, "changes": confCurrent.Changes(v)})
		}),
		// rule(key, value): one event rule as the rule dialog shows it.
		"rule": js.FuncOf(func(_ js.Value, a []js.Value) any {
			if !config.IsEventKey(a[0].String()) {
				return reply(config.RuleInfo{Error: "the name can only use letters, digits and _ (it becomes EVENT_NAME)"})
			}
			return reply(config.RuleInfoOf(a[0].String(), a[1].String()))
		}),
		// output(values): the files to hand back.
		"output": js.FuncOf(func(_ js.Value, a []js.Value) any {
			return reply(confCurrent.Output(values(a[0])))
		}),
		"version": about.Version,
	}
	js.Global().Set("dtConf", js.ValueOf(api))
	if ready := js.Global().Get("dtConfReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {} // keep answering
}
