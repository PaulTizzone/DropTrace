// SPDX-License-Identifier: GPL-3.0-or-later

package window

import (
	"unsafe"
)

// put_Bounds takes a RECT by value. On x64 Windows a 16-byte struct is passed
// as a pointer to a copy.
func putBounds(controller uintptr, rc rect) {
	comCall(controller, ctlPutBounds, uintptr(unsafe.Pointer(&rc)))
}
