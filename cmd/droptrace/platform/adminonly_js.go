// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "errors"

// CheckAdminOnly: the Configurator runs nothing.
func CheckAdminOnly(string) (string, error) { return "", errors.New("not in the Configurator") }
