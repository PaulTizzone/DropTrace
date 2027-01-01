// SPDX-License-Identifier: GPL-3.0-or-later

package update

import "github.com/PaulTizzone/droptrace/cmd/droptrace/platform"

func initSystem() string { return platform.DetectInit() }
