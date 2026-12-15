package qr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	rscqr "rsc.io/qr"
)

// QuietZone is the width, in modules, of the light border that a reader needs
// around the code (ISO/IEC 18004). [Code.Terminal] draws it; a front end that
// draws [Code.Matrix] itself leaves the same border.
const QuietZone = 4

// The half-block characters: each one shows two modules of one column, the
// upper and the lower, and fills the half that shows a light module.
const (
	upperHalf = "▀" // upper light, lower dark
	lowerHalf = "▄" // upper dark, lower light
	fullBlock = "█" // both light
	noBlock   = " " // both dark
)

// Code is the QR code of a text.
type Code struct {
	// modules holds the rows top to bottom; true is a dark module. There is
	// no quiet zone in it.
	modules [][]bool
}

// Encode returns the QR code of text at error correction level M. It refuses
// an empty text and a text that is too long for a QR code.
func Encode(text string) (*Code, error) {
	if text == "" {
		return nil, errors.New("qr: there is no text to encode")
	}
	c, err := rscqr.Encode(text, rscqr.M)
	if err != nil {
		return nil, fmt.Errorf("qr: %w", err)
	}
	modules := make([][]bool, c.Size)
	for y := range modules {
		modules[y] = make([]bool, c.Size)
		for x := range modules[y] {
			modules[y][x] = c.Black(x, y)
		}
	}
	return &Code{modules: modules}, nil
}

// Matrix returns the modules of the code row by row, top to bottom, each row
// from left to right; true is a dark module. The matrix is square and has no
// quiet zone (see [QuietZone]). The rows are a copy.
func (c *Code) Matrix() [][]bool {
	m := make([][]bool, len(c.modules))
	for y, row := range c.modules {
		m[y] = append([]bool(nil), row...)
	}
	return m
}

// Terminal draws the code with its quiet zone for a terminal, in half-block
// characters. A light module is drawn in the terminal's text colour and a dark
// one is left as the background, so the code reads as printed on the usual
// light-on-dark terminal, as NetBird's login draws it. Every line ends with
// "\n".
func (c *Code) Terminal() string {
	n := len(c.modules) + 2*QuietZone
	// light reports whether the module at (x, y) of the code with its quiet
	// zone is light. A row below the quiet zone is the background.
	light := func(x, y int) bool {
		if y >= n {
			return false
		}
		cx, cy := x-QuietZone, y-QuietZone
		if cx < 0 || cy < 0 || cx >= len(c.modules) || cy >= len(c.modules) {
			return true
		}
		return !c.modules[cy][cx]
	}
	var b strings.Builder
	for y := 0; y < n; y += 2 {
		for x := 0; x < n; x++ {
			switch upper, lower := light(x, y), light(x, y+1); {
			case upper && lower:
				b.WriteString(fullBlock)
			case upper:
				b.WriteString(upperHalf)
			case lower:
				b.WriteString(lowerHalf)
			default:
				b.WriteString(noBlock)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// SVG draws the code with its quiet zone as an SVG image: a white square with
// one black path of the dark modules, one unit per module, in a viewBox of
// the code with its quiet zone. It has no size of its own: the page sizes it.
// The colours are fixed, black on white, so that the code reads in a light and
// in a dark theme. label is the accessible name of the image (role="img");
// it is escaped. The image has no script, style or link.
func (c *Code) SVG(label string) string {
	n := len(c.modules) + 2*QuietZone
	size := strconv.Itoa(n)
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + size + ` ` + size + `" role="img" aria-label="`)
	b.WriteString(svgEscaper.Replace(label))
	b.WriteString(`" shape-rendering="crispEdges"><rect width="` + size + `" height="` + size + `" fill="#fff"/><path fill="#000" d="`)
	for y, row := range c.modules {
		for x := 0; x < len(row); x++ {
			if !row[x] {
				continue
			}
			// One run of dark modules on this row is one rectangle.
			end := x
			for end < len(row) && row[end] {
				end++
			}
			b.WriteString("M" + strconv.Itoa(x+QuietZone) + " " + strconv.Itoa(y+QuietZone) + "h" + strconv.Itoa(end-x) + "v1h-" + strconv.Itoa(end-x) + "z")
			x = end
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

var svgEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
