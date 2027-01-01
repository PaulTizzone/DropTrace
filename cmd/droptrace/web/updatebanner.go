// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"net/http"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/update"
)

// The dashboard's update banner (#81): a newer release, from the last check
// this process made (the desktop app's or the service's, both only with
// UPDATE_CHECK on), which security issues it fixes (#147), and how to update
// this install. The Viewer never checks, so it never has one.
//
//	GET /app/update   {available:false} or {available, current, latest, url, how, install, security, unchecked, package_note}

// releasesPage is where the banner's release link may point: GitHub's answer
// is only passed on when it's one of DropTrace's own release pages.
const releasesPage = "https://github.com/PaulTizzone/droptrace/releases/"

type updateBannerInfo struct {
	Available bool          `json:"available"`
	Current   string        `json:"current,omitempty"`
	Latest    string        `json:"latest,omitempty"`
	URL       string        `json:"url,omitempty"` // the release page
	How       *update.HowTo `json:"how,omitempty"`
	Install   bool          `json:"install,omitempty"` // the desktop app can install it now

	Security    string `json:"security,omitempty"`     // what it fixes, when it's a security update for this install
	Unchecked   bool   `json:"unchecked,omitempty"`    // whether it's one couldn't be checked
	PackageNote string `json:"package_note,omitempty"` // where a package manager does the updating
}

func (a *App) updateBanner(rw http.ResponseWriter, r *http.Request) {
	info := update.Available()
	if info == nil || a.Viewer != nil {
		WriteJSON(rw, updateBannerInfo{})
		return
	}
	how := update.HowToUpdate()
	page := releasesPage + "latest"
	if strings.HasPrefix(info.URL, releasesPage) {
		page = info.URL
	}
	out := updateBannerInfo{Available: true, Current: about.Version, Latest: info.Version, URL: page, How: &how,
		Security: info.SecurityText(), Unchecked: info.FixesUnknown != nil, PackageNote: update.PackageNote()}
	if a.Native != nil && a.UpdateReady != nil {
		out.Install = a.UpdateReady()
	}
	WriteJSON(rw, out)
}
