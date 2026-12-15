package qr

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestQRSVG reads the SVG drawing back into modules: the viewBox is the code
// with its quiet zone, the background is white, every rectangle of the path
// is one run of dark modules of one row, and together they are exactly the
// dark modules of the matrix, shifted by the quiet zone.
func TestQRSVG(t *testing.T) {
	c, err := Encode("https://hub.example:8443/join#code=MN-7K3Q-9FXT-AB12")
	if err != nil {
		t.Fatal(err)
	}
	m := c.Matrix()
	n := len(m) + 2*QuietZone
	svg := c.SVG(`QR code "join" <&>`)
	size := strconv.Itoa(n)
	for _, want := range []string{
		`viewBox="0 0 ` + size + ` ` + size + `"`, `role="img"`, `aria-label="QR code &quot;join&quot; &lt;&amp;&gt;"`,
		`<rect width="` + size + `" height="` + size + `" fill="#fff"/>`, `<path fill="#000" d="`, `shape-rendering="crispEdges"`,
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("the SVG lacks %s:\n%s", want, svg)
		}
	}
	for _, bad := range []string{"<script", "style", "href", "on"} {
		if bad == "on" {
			if regexp.MustCompile(`\son[a-z]+=`).MatchString(svg) {
				t.Error("the SVG has an event attribute")
			}
			continue
		}
		if strings.Contains(svg, bad) {
			t.Errorf("the SVG contains %q", bad)
		}
	}
	d := regexp.MustCompile(` d="([^"]*)"`).FindStringSubmatch(svg)
	if d == nil {
		t.Fatal("no path data")
	}
	dark := make([][]bool, n)
	for y := range dark {
		dark[y] = make([]bool, n)
	}
	runs := regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`).FindAllStringSubmatch(d[1], -1)
	if got := strings.Join(regexp.MustCompile(`M\d+ \d+h\d+v1h-\d+z`).FindAllString(d[1], -1), ""); got != d[1] {
		t.Fatalf("the path has parts that are not runs: %q", d[1])
	}
	for _, r := range runs {
		x, _ := strconv.Atoi(r[1])
		y, _ := strconv.Atoi(r[2])
		w, _ := strconv.Atoi(r[3])
		if r[3] != r[4] || w < 1 {
			t.Fatalf("a run that does not close: %q", r[0])
		}
		for i := x; i < x+w; i++ {
			if dark[y][i] {
				t.Fatalf("module (%d,%d) drawn twice", i, y)
			}
			dark[y][i] = true
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			cx, cy := x-QuietZone, y-QuietZone
			want := cx >= 0 && cy >= 0 && cx < len(m) && cy < len(m) && m[cy][cx]
			if dark[y][x] != want {
				t.Fatalf("module (%d,%d) of the drawing is dark=%v, the code says %v", x, y, dark[y][x], want)
			}
		}
	}
}
