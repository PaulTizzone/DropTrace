// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	_ "embed"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// releaseKeyPEM is the public key each release's SHA256SUMS is signed with
// (docs/SIGNING.md). It stays here, where the docs and the release workflow
// find it, and goes to the update package before anything runs.
//
//go:embed release-key.pem
var releaseKeyPEM []byte

func init() { update.ReleaseKeyPEM = releaseKeyPEM }
