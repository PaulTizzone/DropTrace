// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || windows

package main

import (
	"fmt"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// takeYes takes --yes (or -y) out of `set`'s arguments.
func takeYes(opts []string) (rest []string, yes bool) {
	for _, o := range opts {
		if o == "--yes" || o == "-y" {
			yes = true
			continue
		}
		rest = append(rest, o)
	}
	return rest, yes
}

// okToClear shows the removed settings that hold the person's own dates and
// words and asks before `set --clear-removed` takes them out (#134). With
// none there's nothing to ask.
func okToClear(notes []config.RemovedNote) bool {
	if len(notes) == 0 {
		return true
	}
	fmt.Println("These old settings hold your own dates and notes. The Diagnostics tab replaces them:\nadd there anything you want to keep, as removing them can't be undone.")
	for _, n := range notes {
		fmt.Printf("  %s: %s  (%s)\n", n.Label, n.Value, n.Key)
	}
	return askYes("Remove them? [y/N] ", "remove them")
}
