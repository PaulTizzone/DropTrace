// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"os"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

func Die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, about.Name+": "+format+"\n", a...)
	LogError(fmt.Sprintf(format, a...))
	os.Exit(1)
}

// Readable says whether this user can open a file for reading.
func Readable(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func DirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// WriteFileAtomic writes a file through a temporary one beside it, so a
// reader never sees half of it.
func WriteFileAtomic(path string, b []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, perm); err != nil {
		return err
	}
	return ReplaceFile(tmp, path) // retries a moment if a reader has it open (Windows)
}

// ReplaceFile moves src over dst, retrying briefly in case a reader (the tray
// app, Notepad) has dst open at that instant.
func ReplaceFile(src, dst string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	os.Remove(src)
	return err
}
