package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Update checks. Only the tray app does this, only when UPDATE_CHECK is on,
// and only by asking GitHub for the latest release. Installing an update
// downloads the MSI, checks it against the release's SHA256SUMS, and runs it
// through UAC: nothing is installed without an administrator saying yes.

const releasesAPI = "https://api.github.com/repos/PaulTizzone/droptrace/releases/latest"

type releaseInfo struct {
	Version string // e.g. v0.2.0
	URL     string // the release page
	MSI     string // download URL of the MSI for this machine
	MSIName string
	Sums    string // download URL of SHA256SUMS
}

var httpClient = &http.Client{Timeout: 60 * time.Second}

func fetchLatestRelease() (*releaseInfo, error) {
	req, _ := http.NewRequest("GET", releasesAPI, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", progName+"/"+version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var r struct {
		Tag    string `json:"tag_name"`
		URL    string `json:"html_url"`
		Draft  bool   `json:"draft"`
		Pre    bool   `json:"prerelease"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return nil, err
	}
	info := &releaseInfo{Version: r.Tag, URL: r.URL}
	arch := msiArch()
	for _, a := range r.Assets {
		switch {
		case a.Name == "SHA256SUMS":
			info.Sums = a.URL
		case strings.HasSuffix(a.Name, "-"+arch+".msi"):
			info.MSI, info.MSIName = a.URL, a.Name
		}
	}
	return info, nil
}

func msiArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "x64"
}

// newerVersion says whether release tag a is newer than b (v1.2.3 style).
// A "dev" build never offers updates.
func newerVersion(a, b string) bool {
	if b == "dev" || b == "" {
		return false
	}
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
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

// downloadFile saves url to path, refusing anything bigger than max bytes.
func downloadFile(url, path string, max int64) error {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", progName+"/"+version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed: %s", resp.Status)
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
	}
	return err
}

// checkSHA256 checks a file against the line for name in a SHA256SUMS file.
func checkSHA256(path, name, sums string) error {
	want := ""
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return fmt.Errorf("%s isn't listed in SHA256SUMS", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("the download's checksum doesn't match (got %s, expected %s)", got, want)
	}
	return nil
}
