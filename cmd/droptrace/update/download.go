// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The most a release file may be: the programs are about 10 MB, the MSIs and
// ZIPs about 20 MB.
const maxReleaseFile = 200 << 20

// DownloadVerified is `droptrace update`'s download: SHA256SUMS and its
// signature, checked with the release key, then each named file of the
// release into dir, each checked against SHA256SUMS. Nothing is used until
// every check has passed. dir must be a folder only administrators can
// change, so nothing swaps a file between its check and its use.
func DownloadVerified(r *ReleaseInfo, dir string, names ...string) error {
	if r.Sums == "" || r.SumsSig == "" {
		return fmt.Errorf("%s's release has no signed checksums (SHA256SUMS and SHA256SUMS.sig), so its files can't be checked", r.Version)
	}
	keys, err := ParseReleaseKeys(ReleaseKeyPEM)
	if err != nil {
		return err
	}
	sumsPath, sigPath := filepath.Join(dir, "SHA256SUMS"), filepath.Join(dir, "SHA256SUMS.sig")
	if err := DownloadFile(r.Sums, sumsPath, 1<<20); err != nil {
		return fmt.Errorf("downloading SHA256SUMS: %w", err)
	}
	if err := DownloadFile(r.SumsSig, sigPath, 4<<10); err != nil {
		return fmt.Errorf("downloading SHA256SUMS.sig: %w", err)
	}
	sums, err := os.ReadFile(sumsPath)
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return err
	}
	if err := verifySums(keys, sums, sig); err != nil {
		return err
	}
	for _, name := range names {
		url := r.Assets[name]
		if url == "" {
			return notInRelease(fmt.Sprintf("%s's release has no %s", r.Version, name))
		}
		p := filepath.Join(dir, name)
		if err := DownloadFile(url, p, maxReleaseFile); err != nil {
			return fmt.Errorf("downloading %s: %w", name, err)
		}
		if _, err := checkSHA256(p, name, string(sums)); err != nil {
			os.Remove(p)
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// ExtractFiles takes the named files from the top of a ZIP (a checked
// release's portable ZIP) into dir, refusing any that's missing. Nothing
// else in it is written.
func ExtractFiles(zipPath, dir string, names ...string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	for _, f := range zr.File {
		if !want[f.Name] || f.FileInfo().IsDir() {
			continue
		}
		if err := extractOne(f, filepath.Join(dir, f.Name)); err != nil { // #nosec G305 -- only the release's own file names, picked from the list above
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		delete(want, f.Name)
	}
	for n := range want {
		return fmt.Errorf("%s has no %s", filepath.Base(zipPath), n)
	}
	return nil
}

func extractOne(f *zip.File, dst string) error {
	if strings.ContainsAny(f.Name, `/\`) {
		return errors.New("not a top-level file")
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, maxReleaseFile+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxReleaseFile {
		err = errors.New("bigger than a release's file")
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

// notInRelease is ErrNotInRelease, in its own words.
type notInRelease string

func (e notInRelease) Error() string        { return string(e) }
func (e notInRelease) Is(target error) bool { return target == ErrNotInRelease }
