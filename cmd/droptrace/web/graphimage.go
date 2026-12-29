// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
)

// graphImageMax is the largest picture of a graph the page may ask to save,
// and graphImageSide its longest side in pixels (the page's are 2400 across).
const (
	graphImageMax  = 8 << 20
	graphImageSide = 6000
)

// graphNames are the graphs the page can save (GRAPHS in graphs.js), the only
// names a saved picture may take.
var graphNames = map[string]bool{"latency": true, "packet-loss": true, "jitter": true, "downtime": true,
	"dns-tcp": true, "probes-latency": true, "probes-loss": true, "by-hour": true, "by-day": true, "by-week": true, "by-month": true}

// GraphImage takes the desktop window's request to save a picture of a graph
// (#116) and gives the file to save. The page draws the picture, so nothing
// about it is taken on trust: it must be a PNG of a sane size, what's saved
// is that picture encoded again (nothing else that came with it), and the
// file's name is made here.
func GraphImage(body []byte) (name string, data []byte, err error) {
	var in struct {
		Graph string `json:"graph"`
		From  int64  `json:"from"`
		To    int64  `json:"to"`
		PNG   []byte `json:"png"` // base64
	}
	if len(body) > graphImageMax*4/3+4096 {
		return "", nil, fmt.Errorf("the picture is too big (%s at most)", human.Bytes(graphImageMax))
	}
	if json.Unmarshal(body, &in) != nil || !graphNames[in.Graph] {
		return "", nil, errors.New("not a graph")
	}
	if in.From <= 0 || in.To <= in.From || in.To > time.Now().AddDate(10, 0, 0).Unix() {
		return "", nil, errors.New("not a period")
	}
	// The size first: a small file can claim a picture that fills the memory.
	c, err := png.DecodeConfig(bytes.NewReader(in.PNG))
	if err != nil {
		return "", nil, errors.New("not a PNG picture")
	}
	if c.Width > graphImageSide || c.Height > graphImageSide {
		return "", nil, errors.New("the picture is too big")
	}
	img, err := png.Decode(bytes.NewReader(in.PNG))
	if err != nil {
		return "", nil, errors.New("not a PNG picture")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", nil, err
	}
	return analyser.ExportName("graph-"+in.Graph, time.Unix(in.From, 0), time.Unix(in.To, 0)) + ".png", out.Bytes(), nil
}
