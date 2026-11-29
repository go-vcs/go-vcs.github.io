//go:build js && wasm

// Command playground-wasm exposes demo.Run to the page as goVcsRun(name,
// input, opts) and keeps the Go runtime alive. It adds no logic of its own and
// imports no network package.
package main

import (
	"syscall/js"

	"github.com/go-vcs/go-vcs.github.io/playground/demo"
)

func main() {
	js.Global().Set("goVcsRun", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 3 {
			return `{"ok":false,"error":"goVcsRun(name, input, opts) takes three strings"}`
		}
		return demo.Run(args[0].String(), args[1].String(), args[2].String())
	}))
	js.Global().Set("goVcsReady", true)
	select {}
}
