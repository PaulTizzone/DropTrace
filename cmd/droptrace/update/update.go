// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// Update checks. The desktop app and the service do this, only when
// UPDATE_CHECK is on, by asking GitHub for the latest release (the newest
// one, pre-releases included, when this is a pre-release such as
// v1.0.0-beta.1: someone testing those wants the next one), and for a newer
// one which security issues it fixes (releasefile.go). Installing an update
// downloads the MSI, checks SHA256SUMS's signature (SHA256SUMS.sig) and the
// MSI against SHA256SUMS, and runs it through UAC: nothing is installed
// without an administrator saying yes.

// releasesAPI is GitHub's list of DropTrace's releases. Only a test build
// (testsource.go) changes it.
var releasesAPI = "https://api.github.com/repos/PaulTizzone/droptrace/releases"

type ReleaseInfo struct {
	Version string // e.g. v0.2.0
	URL     string // the release page
	MSI     string // download URL of the MSI for this machine
	MSIName string
	Sums    string            // download URL of SHA256SUMS
	SumsSig string            // download URL of SHA256SUMS.sig
	Assets  map[string]string // every file in the release, by name: its download URL

	// From its release.json (LoadFixes, releasefile.go), for a newer release:
	File         *ReleaseFile  // nil until it's been read and has passed its checks
	Fixes        []SecurityFix // the security fixes this install is missing, newest first
	FixesUnknown error         // why release.json couldn't be used
}

// httpClient never follows a redirect from HTTPS to plain HTTP.
var httpClient = &http.Client{Timeout: 60 * time.Second, CheckRedirect: netprobe.NoDowngrade}

type ghRelease struct {
	Tag       string    `json:"tag_name"`
	URL       string    `json:"html_url"`
	Draft     bool      `json:"draft"`
	Published time.Time `json:"published_at"`
	Assets    []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func FetchLatestRelease() (*ReleaseInfo, error) {
	var r ghRelease
	if preRelease(about.Version) == "" {
		if err := askReleases("/latest", &r); err != nil {
			return nil, err
		}
		return releaseInfo(r, msiArch()), nil
	}
	list, err := fetchReleases()
	if err != nil {
		return nil, err
	}
	found := false
	for _, rel := range list {
		if !rel.Draft && (!found || NewerVersion(rel.Tag, r.Tag)) {
			r, found = rel, true
		}
	}
	if !found {
		return nil, errors.New("GitHub lists no releases")
	}
	return releaseInfo(r, msiArch()), nil
}

// fetchReleases asks GitHub for the newest 30 releases, drafts and
// pre-releases included.
func fetchReleases() ([]ghRelease, error) {
	var list []ghRelease
	err := askReleases("?per_page=30", &list)
	return list, err
}

// askReleases asks GitHub's releases API for what (after its address) into
// answer.
func askReleases(what string, answer any) error {
	req, err := http.NewRequest("GET", releasesAPI+what, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if (resp.StatusCode == 403 || resp.StatusCode == 429) && resp.Header.Get("X-RateLimit-Remaining") == "0" {
			return errors.New("GitHub's limit on checks from this address was reached: try again in an hour")
		}
		return fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(answer)
}

// MSIName is the name of DropTrace's own MSI in a release (build.ps1's), by
// its exact name: the release holds the Viewer's MSI too (#112).
func MSIName(tag, arch string) string { return "DropTrace-" + tag + "-" + arch + ".msi" }

// releaseInfo is what the updates need from a release, for this machine's
// MSI (arch x64 or arm64).
func releaseInfo(r ghRelease, arch string) *ReleaseInfo {
	info := &ReleaseInfo{Version: r.Tag, URL: r.URL, Assets: map[string]string{}}
	for _, a := range r.Assets {
		name := path.Base(a.Name) // a file name, never a path
		info.Assets[name] = a.URL
		switch name {
		case "SHA256SUMS":
			info.Sums = a.URL
		case "SHA256SUMS.sig":
			info.SumsSig = a.URL
		case MSIName(r.Tag, arch):
			info.MSI, info.MSIName = a.URL, name
		}
	}
	return info
}

// UpdateAnswer is what "Check for updates now" says: always something, even
// when nothing is newer or the check failed (#11).
type UpdateAnswer struct {
	Info   *ReleaseInfo // the latest release, when the check worked
	Newer  bool         // Info is newer than this version
	Failed bool
	Text   string
}

// StepReporter, when set, puts an update's steps in the system log: the
// desktop app's (web.App.NoteUpdateStep). step is started, cancelled or
// failed, to the version being installed, reason FailReason's or another of
// the engine's UpdateFailReasons.
var StepReporter func(step, to, reason string)

// ReportStep tells StepReporter of a step, when there is one.
func ReportStep(step, to, reason string) {
	if StepReporter != nil {
		StepReporter(step, to, reason)
	}
}

// Reporter hears each check's result: the desktop app passes it on to the
// monitor for the system log (#48). asked is a check someone asked for; info
// is the newest release, nil when err says why the check didn't work.
var Reporter func(asked bool, info *ReleaseInfo, err error)

// Check asks GitHub for the latest release, like FetchLatestRelease, and for
// a newer one which security issues it fixes (LoadFixes). It keeps the answer
// for the dashboard's banner (Available) and tells Reporter how it went.
func Check(asked bool) (*ReleaseInfo, error) {
	info, err := FetchLatestRelease()
	if err == nil {
		LoadFixes(info)
		Remember(info)
	}
	if Reporter != nil {
		Reporter(asked, info, err)
	}
	return info, err
}

// CheckUpdateNow asks GitHub for the latest release whatever UPDATE_CHECK
// says. It installs nothing.
func CheckUpdateNow() UpdateAnswer {
	if about.Version == "dev" || about.Version == "" {
		return UpdateAnswer{Text: "This is a development build: it doesn't check for updates."}
	}
	info, err := Check(true)
	if err != nil {
		return UpdateAnswer{Failed: true, Text: "The check for updates didn't work: " + err.Error() + "."}
	}
	if !NewerVersion(info.Version, about.Version) {
		return UpdateAnswer{Info: info, Text: "You have the newest version (" + about.Version + ")."}
	}
	return UpdateAnswer{Info: info, Newer: true, Text: AvailableText(info)}
}

// AvailableText says a newer release is out, and the security issues it
// fixes, or that whether it fixes any couldn't be checked.
func AvailableText(info *ReleaseInfo) string {
	s := "DropTrace " + info.Version + " is available (you have " + about.Version + ")."
	switch {
	case len(info.Fixes) > 0:
		return "Security update: " + s + " It fixes: " + info.SecurityText()
	case info.FixesUnknown != nil:
		return s + " Whether it fixes a security issue couldn't be checked: " + info.FixesUnknown.Error() + "."
	}
	return s
}

// Newer says whether this release is newer than the running version.
func (r *ReleaseInfo) Newer() bool { return NewerVersion(r.Version, about.Version) }

func msiArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

// NewerVersion says whether release tag a is newer than b (v1.2.3 style,
// with an optional pre-release part: v1.0.0-alpha.2 comes before v1.0.0).
// A "dev" build never offers updates.
func NewerVersion(a, b string) bool {
	if b == "dev" || b == "" {
		return false
	}
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return comparePre(preRelease(a), preRelease(b)) > 0
}

func versionParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out [3]int
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// preRelease is the part after "-" (without build metadata), or "".
func preRelease(v string) string {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, '-'); i >= 0 {
		return v[i+1:]
	}
	return ""
}

// comparePre orders pre-release parts as semantic versioning does: none is
// newest; otherwise dot-separated fields, numbers below words.
func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	fa, fb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(fa) && i < len(fb); i++ {
		na, ea := strconv.Atoi(fa[i])
		nb, eb := strconv.Atoi(fb[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				if na > nb {
					return 1
				}
				return -1
			}
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		case fa[i] != fb[i]:
			return strings.Compare(fa[i], fb[i])
		}
	}
	switch {
	case len(fa) > len(fb):
		return 1
	case len(fa) < len(fb):
		return -1
	}
	return 0
}

// DownloadError is a file that couldn't be downloaded, as against one that
// came but failed its check (FailReason).
type DownloadError struct{ Err error }

func (e *DownloadError) Error() string { return e.Err.Error() }
func (e *DownloadError) Unwrap() error { return e.Err }

// ErrNotInRelease is a file the release doesn't have.
var ErrNotInRelease = errors.New("the release has no such file")

// FailReason says why DownloadVerified failed, as the system log's update
// lines name it: download, missing, or check (anything else: the release's
// signature or a checksum, or a release without them).
func FailReason(err error) string {
	var de *DownloadError
	switch {
	case errors.As(err, &de):
		return "download"
	case errors.Is(err, ErrNotInRelease):
		return "missing"
	}
	return "check"
}

// DownloadFile saves url to path, refusing anything bigger than max bytes.
// A download that fails is a *DownloadError.
func DownloadFile(url, path string, max int64) error {
	if !strings.HasPrefix(url, "https://") {
		return &DownloadError{fmt.Errorf("refusing to download %s: not https://", url)}
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return &DownloadError{err}
	}
	req.Header.Set("User-Agent", about.Name+"/"+about.Version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return &DownloadError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return &DownloadError{fmt.Errorf("download failed: %s", resp.Status)}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = errors.New("the download was bigger than expected")
	}
	if err != nil {
		os.Remove(path)
		return &DownloadError{err}
	}
	return nil
}

// wantedSum is the checksum SHA256SUMS lists for name.
func wantedSum(name, sums string) (string, error) {
	want := ""
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return "", fmt.Errorf("%s isn't listed in SHA256SUMS", name)
	}
	return want, nil
}

// checkSum checks a file already in memory against SHA256SUMS.
func checkSum(b []byte, name, sums string) error {
	want, err := wantedSum(name, sums)
	if err != nil {
		return err
	}
	if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != want {
		return fmt.Errorf("%s's checksum doesn't match", name)
	}
	return nil
}

// checkSHA256 checks a file against the line for name in a SHA256SUMS file.
func checkSHA256(path, name, sums string) (string, error) {
	want, err := wantedSum(name, sums)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return "", fmt.Errorf("the download's checksum doesn't match (got %s, expected %s)", got, want)
	}
	return want, nil
}

// ReleaseKeyPEM is the public key that signs each release's SHA256SUMS
// (SHA256SUMS.sig: ECDSA P-256 over SHA-256, in the DER form openssl
// writes). Only release.yml's publish job can use the private key, and only
// once Paul approves the run (docs/SIGNING.md). More than one key may be
// listed, so a new key can be trusted a release before it's used.
// install.sh and install.ps1 hold the same key (a test checks). It's
// cmd/droptrace/release-key.pem, which main hands over at start.
var ReleaseKeyPEM []byte

// ParseReleaseKeys reads every P-256 public key in a PEM file.
func ParseReleaseKeys(b []byte) ([]*ecdsa.PublicKey, error) {
	var keys []*ecdsa.PublicKey
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			break
		}
		if blk.Type != "PUBLIC KEY" {
			return nil, fmt.Errorf("release key: unexpected %s block", blk.Type)
		}
		k, err := x509.ParsePKIXPublicKey(blk.Bytes)
		if err != nil {
			return nil, fmt.Errorf("release key: %w", err)
		}
		ec, ok := k.(*ecdsa.PublicKey)
		if !ok || ec.Curve != elliptic.P256() {
			return nil, errors.New("release key: not an ECDSA P-256 key")
		}
		keys = append(keys, ec)
	}
	if len(keys) == 0 {
		return nil, errors.New("release key: none found")
	}
	return keys, nil
}

// verifySums checks SHA256SUMS against its signature with any of keys.
func verifySums(keys []*ecdsa.PublicKey, sums, sig []byte) error {
	h := sha256.Sum256(sums)
	for _, k := range keys {
		if ecdsa.VerifyASN1(k, h[:], sig) {
			return nil
		}
	}
	return errors.New("the release's checksums (SHA256SUMS) aren't signed with DropTrace's release key")
}

// CheckSignedSHA256 checks SHA256SUMS's signature with the release key, then
// the file at path against the line for name in it.
func CheckSignedSHA256(path, name string, sums, sig []byte) (string, error) {
	keys, err := ParseReleaseKeys(ReleaseKeyPEM)
	if err != nil {
		return "", err
	}
	if err := verifySums(keys, sums, sig); err != nil {
		return "", err
	}
	return checkSHA256(path, name, string(sums))
}

// StageUpdate is install-update's check, run elevated. The tray app has
// already checked the MSI, but in the person's temp folder, where their own
// programs could swap any of the files afterwards. So this reads SHA256SUMS
// and its signature into memory, checks the signature with keys, copies the
// MSI into dir (a folder only administrators can change) and checks the copy
// against SHA256SUMS's line for its name. Only an MSI from a release signed
// with the release key gets through, whatever the caller passes. It returns
// the copy's path; a copy that fails is removed.
func StageUpdate(dir, msi, sumsPath, sigPath string, keys []*ecdsa.PublicKey) (string, error) {
	name := filepath.Base(msi)
	if !strings.EqualFold(filepath.Ext(name), ".msi") {
		return "", fmt.Errorf("%s isn't an MSI", name)
	}
	readMax := func(p string, max int64) ([]byte, error) {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, max+1))
		if err == nil && int64(len(b)) > max {
			err = fmt.Errorf("%s is larger than a release's", filepath.Base(p))
		}
		return b, err
	}
	sums, err := readMax(sumsPath, 1<<20)
	if err != nil {
		return "", err
	}
	sig, err := readMax(sigPath, 4<<10)
	if err != nil {
		return "", err
	}
	if err := verifySums(keys, sums, sig); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, name)
	in, err := os.Open(msi)
	if err != nil {
		return "", err
	}
	defer in.Close()
	os.Remove(dst)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, io.LimitReader(in, 200<<20))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		_, err = checkSHA256(dst, name, string(sums))
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}
