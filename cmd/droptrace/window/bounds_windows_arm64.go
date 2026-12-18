// SPDX-License-Identifier: GPL-3.0-or-later

package window

// put_Bounds takes a RECT by value. On ARM64 Windows a 16-byte struct travels
// in two registers: left and top in the first, right and bottom in the second.
func putBounds(controller uintptr, rc rect) {
	lo := uintptr(uint32(rc.Left)) | uintptr(uint32(rc.Top))<<32
	hi := uintptr(uint32(rc.Right)) | uintptr(uint32(rc.Bottom))<<32
	comCall(controller, ctlPutBounds, lo, hi)
}
