// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestGraphImage(t *testing.T) {
	pic := func(w, h int) []byte {
		var b bytes.Buffer
		png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
		return b.Bytes()
	}
	ask := func(graph string, from, to int64, p []byte) (string, []byte, error) {
		b, _ := json.Marshal(map[string]any{"graph": graph, "from": from, "to": to, "png": p})
		return GraphImage(b)
	}
	good := pic(40, 20)
	// What came with the picture isn't saved with it.
	name, out, err := ask("latency", 1798000000, 1798003600, append(append([]byte{}, good...), "<script>extra</script>"...))
	if err != nil || !strings.HasPrefix(name, "droptrace-graph-latency-") || !strings.HasSuffix(name, ".png") || bytes.Contains(out, []byte("script")) {
		t.Fatalf("%q, %d bytes, %v", name, len(out), err)
	}
	if c, err := png.DecodeConfig(bytes.NewReader(out)); err != nil || c.Width != 40 || c.Height != 20 {
		t.Errorf("saved picture: %+v %v", c, err)
	}
	for what, f := range map[string]func() (string, []byte, error){
		"a name of its own": func() (string, []byte, error) { return ask("../evil", 1798000000, 1798003600, good) },
		"no period":         func() (string, []byte, error) { return ask("latency", 0, 0, good) },
		"backwards":         func() (string, []byte, error) { return ask("latency", 1798003600, 1798000000, good) },
		"not a PNG":         func() (string, []byte, error) { return ask("latency", 1798000000, 1798003600, []byte("GIF89a")) },
		"cut short":         func() (string, []byte, error) { return ask("latency", 1798000000, 1798003600, good[:len(good)-20]) },
		"too wide": func() (string, []byte, error) {
			return ask("latency", 1798000000, 1798003600, pic(graphImageSide+1, 1))
		},
		"too long": func() (string, []byte, error) { return GraphImage(make([]byte, graphImageMax*2)) },
		"not JSON": func() (string, []byte, error) { return GraphImage([]byte("x")) },
	} {
		if name, _, err := f(); err == nil {
			t.Errorf("%s: saved as %q", what, name)
		}
	}
}

// Every graph the page has can be saved.
func TestGraphNamesMatchPage(t *testing.T) {
	js, err := os.ReadFile("graphs.js")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	// A graph's name is a string, or one string for each unit (by-hour, by-day…).
	name := regexp.MustCompile(`"([^"]+)"`)
	for _, line := range regexp.MustCompile(`file: (?:"[^"]+"|r => .*?\[r\.unit\])`).FindAllString(string(js), -1) {
		for _, m := range name.FindAllStringSubmatch(line, -1) {
			seen[m[1]] = true
			if !graphNames[m[1]] {
				t.Errorf("graphs.js saves %q, which graphNames doesn't have", m[1])
			}
		}
	}
	if len(seen) != len(graphNames) {
		t.Errorf("graphs.js has %d names, graphNames %d", len(seen), len(graphNames))
	}
}
