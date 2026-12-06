//go:build js

package main

// The Configurator's WebAssembly side: the page (configurator/) calls these
// with JSON and gets JSON back. Nothing here touches the network or storage.

import (
	"encoding/json"
	"syscall/js"
)

var confCurrent *confSession

func main() {
	confCurrent, _ = confLoad(modePrograms, nil)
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
		// load(mode, files): files is {"droptrace.conf": "text", ...}, or {}.
		"load": js.FuncOf(func(_ js.Value, a []js.Value) any {
			files := map[string]string{}
			if len(a) < 2 || json.Unmarshal([]byte(a[1].String()), &files) != nil {
				return reply(map[string]string{"error": "couldn't read the files"})
			}
			s, err := confLoad(a[0].String(), files)
			if err != nil {
				return reply(map[string]string{"error": err.Error()})
			}
			confCurrent = s
			return reply(s.payload())
		}),
		// check(values): the settings page's live check.
		"check": js.FuncOf(func(_ js.Value, a []js.Value) any {
			v := values(a[0])
			errs := confCurrent.check(v)
			return reply(map[string]any{"ok": len(errs) == 0, "errors": errs, "changes": confCurrent.changes(v)})
		}),
		// rule(key, value): one event rule as the rule dialog shows it.
		"rule": js.FuncOf(func(_ js.Value, a []js.Value) any {
			if !isEventKey(a[0].String()) {
				return reply(RuleInfo{Error: "the name can only use letters, digits and _ (it becomes EVENT_NAME)"})
			}
			return reply(ruleInfo(a[0].String(), a[1].String()))
		}),
		// output(values): the files to hand back.
		"output": js.FuncOf(func(_ js.Value, a []js.Value) any {
			return reply(confCurrent.output(values(a[0])))
		}),
		"version": version,
	}
	js.Global().Set("dtConf", js.ValueOf(api))
	if ready := js.Global().Get("dtConfReady"); ready.Type() == js.TypeFunction {
		ready.Invoke()
	}
	select {} // keep answering
}
