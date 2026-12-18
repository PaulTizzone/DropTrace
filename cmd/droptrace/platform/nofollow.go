// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "os"

// Writes into a logs folder must never follow a link (#30). The service's own
// user can change the logs folders (it writes them), so if that user were
// compromised it could plant a link there; an administrator's save (a
// baseline, a speed test, `profile network add`) running as root or SYSTEM
// would then write wherever the link points. So:
//
//   - a file that's replaced is written to a new temporary file that must not
//     exist yet (O_EXCL, which also refuses a link) and renamed over the old
//     one (a rename replaces a link rather than following it):
//     WriteNewThenReplace;
//   - a file that's appended to is opened with OpenNoFollow, which refuses a
//     link, a Windows reparse point, anything but a plain file, and a file
//     with more than one hard link;
//   - the folder itself mustn't be a link the service's user could have made:
//     CheckLogFolder.

// LinkError is a file or folder DropTrace won't write through.
type LinkError struct{ Path string }

func (e *LinkError) Error() string {
	return e.Path + " is a link (or not a plain file), so DropTrace won't write to it: a link in the logs folder could send the write somewhere else"
}

// WriteNewThenReplace writes path through path+".tmp", which must not exist
// yet, then renames it over path.
func WriteNewThenReplace(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	os.Remove(tmp) // a leftover, or a link: removing a link removes only the link
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return ReplaceFile(tmp, path)
}
