// SPDX-License-Identifier: GPL-3.0-or-later

//go:build testrelease

package main

import (
	"embed"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// A build for testing updates end to end: packaging/testrelease/make.sh
// writes the stand-in release source's address, release key and certificate
// authority into testrelease/ before building.
//
//go:embed testrelease
var testRelease embed.FS

func init() { // after releasekey.go's: a package's files are initialised in name order
	read := func(name string) []byte {
		b, err := testRelease.ReadFile("testrelease/" + name)
		if err != nil {
			panic(err)
		}
		return b
	}
	update.UseTestSource(string(read("api.txt")), read("key.pem"), read("ca.pem"))
}
