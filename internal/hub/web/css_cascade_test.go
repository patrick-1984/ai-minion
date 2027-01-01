package web

// A small CSS cascade over static/minion.css, for the questions a browser answers
// and a string search cannot: which declaration wins for a given element at a
// given window width. It exists because the first workbench build had two bugs
// that no search for a class name finds: ".menu-btn { display: none }" lost to the
// later ".btn { display: inline-flex }" of the same specificity (the Menu button
// stood beside the permanent rail), and a later rule put the narrow session pane
// back into the normal flow below the page. It handles what minion.css uses:
// type, class, id and attribute selectors, :not(), :where(), :root, descendant
// and child combinators, @media (min-width / max-width), @container (min-width /
// max-width) against a given container width, !important. A selector
// with another pseudo-class or a pseudo-element (:hover, :disabled, ::before)
// describes a state or a part, not the element at rest, and never matches here.
// It is not a browser: layout, inheritance and the real pages stay with the
// Shared browser checks.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// cssEl is an element at rest: a tag, its classes and its attributes.
type cssEl struct {
	tag     string
	classes []string
	attrs   map[string]string
}

func el(tag string, classes string, attrs ...string) cssEl {
	e := cssEl{tag: tag, classes: strings.Fields(classes), attrs: map[string]string{}}
	for i := 0; i+1 < len(attrs); i += 2 {
		e.attrs[attrs[i]] = attrs[i+1]
	}
	return e
}

type cssDecl struct {
	prop, val string
	important bool
}

type cssRule struct {
	sel        string
	decls      []cssDecl
	minW, maxW int // media bounds; maxW 0 means none
	// cMinW, cMaxW are @container bounds (0 means none). The evaluator does not
	// find the container itself: the caller says how wide the element's query
	// container is (valueIn), or valueAt takes it to be as wide as the window.
	cMinW, cMaxW int
	order        int
}

var cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
var cssQuery = regexp.MustCompile(`^@(media|container)(?:\s+\w+)?\s*(\(.*\))$`)
var cssWidth = regexp.MustCompile(`^\(\s*(min|max)-width:\s*(\d+)px\s*\)$`)

// parseCSS reads the rules of a style sheet, with @media and @container (min-width|max-width) blocks.
func parseCSS(t *testing.T, src string) []cssRule {
	t.Helper()
	src = cssComment.ReplaceAllString(src, "")
	var rules []cssRule
	type bounds struct{ minW, maxW, cMinW, cMaxW int }
	var walk func(s string, b bounds)
	walk = func(s string, b bounds) {
		for {
			s = strings.TrimSpace(s)
			if s == "" {
				return
			}
			open := strings.Index(s, "{")
			if open < 0 {
				return
			}
			head := strings.TrimSpace(s[:open])
			depth, end := 1, open+1
			for ; end < len(s) && depth > 0; end++ {
				switch s[end] {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
			body := s[open+1 : end-1]
			s = s[end:]
			if strings.HasPrefix(head, "@media") || strings.HasPrefix(head, "@container") {
				m := cssQuery.FindStringSubmatch(head)
				if m == nil {
					if strings.HasPrefix(head, "@container") {
						t.Fatalf("the cascade evaluator does not understand %q", head)
					}
					continue
				}
				nb, supported := b, true
				for _, condition := range strings.Split(m[2], " and ") {
					width := cssWidth.FindStringSubmatch(condition)
					if width == nil {
						supported = false
						break
					}
					v, _ := strconv.Atoi(width[2])
					switch m[1] + width[1] {
					case "mediamin":
						nb.minW = v
					case "mediamax":
						nb.maxW = v
					case "containermin":
						nb.cMinW = v
					case "containermax":
						nb.cMaxW = v
					}
				}
				if supported {
					walk(body, nb)
				} else if m[1] == "container" {
					t.Fatalf("the cascade evaluator does not understand %q", head)
				}
				continue
			}
			if strings.HasPrefix(head, "@") {
				continue
			}
			var decls []cssDecl
			for _, d := range splitTop(body, ';') {
				k, v, ok := strings.Cut(d, ":")
				if !ok {
					continue
				}
				v = strings.TrimSpace(v)
				imp := strings.HasSuffix(v, "!important")
				v = strings.TrimSpace(strings.TrimSuffix(v, "!important"))
				decls = append(decls, cssDecl{strings.TrimSpace(k), v, imp})
			}
			for _, sel := range splitTop(head, ',') {
				rules = append(rules, cssRule{sel: strings.TrimSpace(sel), decls: decls, minW: b.minW, maxW: b.maxW, cMinW: b.cMinW, cMaxW: b.cMaxW, order: len(rules)})
			}
		}
	}
	walk(src, bounds{})
	return rules
}

func TestUsageDesktopPaceTrackFitsRateAndGap(t *testing.T) {
	css, err := staticFiles.ReadFile("static/usage.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := parseCSS(t, string(css))
	for _, id := range []string{"usage-subscriptions", "usage-accounts"} {
		table := el("table", "usage-table", "id", id)
		for _, width := range []int{390, 768, 1024} {
			if tracks := valueAt(rules, "--usage-tracks", table, nil, width); tracks != "" {
				t.Errorf("#%s at %dpx uses desktop tracks on a narrow screen", id, width)
			}
		}
		// The live stale rate needed 242px including the gap and indent at
		// 13px. Reserve more on wide displays for longer ages and rates.
		for _, fixture := range []struct{ width, need int }{
			{1260, 116}, {1541, 116}, {1599, 116}, {1600, 232}, {1761, 248}, {2100, 256}, {2400, 272}, {3486, 300},
		} {
			value := valueAt(rules, "--usage-tracks", table, nil, fixture.width)
			// Only Subscriptions have the chart, between Reset and Pace.
			var chart float64
			if n, _ := fmt.Sscanf(valueAt(rules, "--usage-spark", table, nil, fixture.width), "%frem", &chart); (n == 1 && chart >= 4.5) != (id == "usage-subscriptions") {
				t.Errorf("#%s at %dpx: the chart column is %grem wide", id, fixture.width, chart)
			}
			if !strings.Contains(value, " var(--usage-spark,) ") {
				t.Errorf("#%s at %dpx has no place for the chart in %q", id, fixture.width, value)
			}
			tracks := splitTop(strings.Replace(value, "var(--usage-spark,) ", "", 1), ' ')
			if len(tracks) < 6 {
				t.Fatalf("#%s at %dpx has no Pace track in %q", id, fixture.width, value)
			}
			pace := strings.TrimSpace(tracks[5])
			var capacity, minimum, share, maximum float64
			if n, err := fmt.Sscanf(pace, "clamp(%frem, %fcqi, %frem)", &minimum, &share, &maximum); n == 3 && err == nil {
				capacity = max(minimum*16, min(share*float64(fixture.width)/100, maximum*16))
			} else if n, err := fmt.Sscanf(pace, "%frem", &minimum); n == 1 && err == nil {
				capacity = minimum * 16
			} else {
				t.Fatalf("#%s at %dpx has an unsupported Pace track width %q", id, fixture.width, pace)
			}
			if fixture.width < 1600 && capacity != float64(fixture.need) {
				t.Errorf("#%s at %dpx gives compact Pace %.1fpx, want %dpx", id, fixture.width, capacity, fixture.need)
			} else if capacity < float64(fixture.need) {
				t.Errorf("#%s at %dpx caps Pace at %.1fpx, need room for at least %dpx", id, fixture.width, capacity, fixture.need)
			}
		}
	}
}

// The chart takes its room from Last checked, with and without the checkbox
// column (act-as has none): the time is then below the harness.
func TestUsageChartColumnLeavesRoomForTheHarness(t *testing.T) {
	css, err := staticFiles.ReadFile("static/usage.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := parseCSS(t, string(css))
	row := []cssEl{el("tr", ""), el("tbody", ""), el("table", "usage-table", "id", "usage-subscriptions"), el("div", "table-wrap usage-table-wrap"), el("div", "usage-page", "id", "usage-page")}
	harness := append([]cssEl{el("td", "usage-secondary")}, row...)
	for _, width := range []int{1260, 1371, 1609, 1761, 2100, 2600} {
		if d := valueAt(rules, "display", el("td", "usage-secondary usage-subscription-checked"), row, width); d != "none" {
			t.Errorf("Last checked keeps its column at %dpx (display %q)", width, d)
		}
		if d := valueAt(rules, "display", el("small", "usage-dim usage-checked-below"), harness, width); d != "block" {
			t.Errorf("the time below the harness is not shown at %dpx (display %q)", width, d)
		}
	}
}

// The bucket checkbox column is always shown in the member's own view of
// Subscriptions, Accounts and Sessions. At every width it stays visible, a
// phone card puts it beside the account name, and the column rules that used
// to count positions still reach the Harness and Last checked headings.
func TestUsageSelectionColumnAtEveryWidth(t *testing.T) {
	css, err := staticFiles.ReadFile("static/usage.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := parseCSS(t, string(css))
	page := el("div", "usage-page", "id", "usage-page")
	for _, id := range []string{"usage-subscriptions", "usage-accounts", "usage-session-rows"} {
		table := []cssEl{el("table", "usage-table", "id", id, "data-sortable", ""), el("div", "table-wrap usage-table-wrap"), page}
		body := append([]cssEl{el("tr", ""), el("tbody", "")}, table...)
		head := append([]cssEl{el("tr", ""), el("thead", "")}, table...)
		for _, w := range []int{320, 390, 600, 768, 1024, 1260, 1440, 1920, 2560} {
			cell := el("td", "usage-choice", "data-usage-choice", "")
			if d := valueAt(rules, "display", cell, body, w); d == "none" {
				t.Errorf("#%s hides the row checkbox at %dpx", id, w)
			}
			if d := valueAt(rules, "display", el("th", "usage-choice", "data-usage-choice", ""), head, w); d == "none" && w > 600 {
				t.Errorf("#%s hides select-all at %dpx", id, w)
			}
			if id == "usage-session-rows" {
				continue
			}
			grid := valueAt(rules, "grid-column", cell, body, w)
			if w <= 600 && (grid != "1" || valueAt(rules, "grid-row", cell, body, w) != "1" || valueAt(rules, "min-width", cell, body, w) != "2.75rem") {
				t.Errorf("#%s phone card at %dpx: checkbox cell grid %q, want column 1 of the first row with a 44px target", id, w, grid)
			}
			if w > 600 && grid != "" {
				t.Errorf("#%s at %dpx places the checkbox in a grid (%q) while it is a table", id, w, grid)
			}
		}
	}
	subs := []cssEl{el("tr", ""), el("thead", ""), el("table", "usage-table", "id", "usage-subscriptions"), el("div", "table-wrap usage-table-wrap"), page}
	if got := valueAt(rules, "min-width", el("th", "usage-secondary usage-harness-head"), subs, 768); got != "5.3rem" {
		t.Errorf("the Harness heading has min-width %q at 768px, want 5.3rem", got)
	}
	if got := valueAt(rules, "min-width", el("th", "usage-secondary usage-subscription-checked"), subs, 768); got != "5.7rem" {
		t.Errorf("the Last checked heading has min-width %q at 768px, want 5.7rem", got)
	}
	if got := valueAt(rules, "min-width", el("th", "usage-choice"), subs, 768); got != "" {
		t.Errorf("the checkbox heading took a text column's min-width %q", got)
	}
	for _, r := range rules {
		if strings.Contains(r.sel, "#usage-subscriptions") && strings.Contains(r.sel, "nth-child") {
			t.Errorf("%q counts Subscriptions columns by position; the optional checkbox column shifts them", r.sel)
		}
	}
}

// splitTop splits s at sep outside parentheses, brackets and quotes.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if strings.TrimSpace(s[start:]) != "" {
		out = append(out, s[start:])
	}
	return out
}

// specificity packs (ids, classes+attributes+pseudo-classes, types) into one number.
type spec [3]int

func (a spec) n() int { return a[0]*1_000_000 + a[1]*1_000 + a[2] }

// matchCompound reports whether the compound selector (no combinators) matches e and its specificity.
func matchCompound(sel string, e cssEl, root bool) (bool, spec) {
	var sp spec
	i := 0
	for i < len(sel) {
		c := sel[i]
		switch {
		case c == '*':
			i++
		case c == '.':
			j := i + 1
			for j < len(sel) && isIdent(sel[j]) {
				j++
			}
			ok := false
			for _, k := range e.classes {
				ok = ok || k == sel[i+1:j]
			}
			if !ok {
				return false, sp
			}
			sp[1]++
			i = j
		case c == '#':
			j := i + 1
			for j < len(sel) && isIdent(sel[j]) {
				j++
			}
			if id, ok := e.attrs["id"]; !ok || id != sel[i+1:j] {
				return false, sp // the element has no such id (most elements of these tests have none)
			}
			sp[0]++
			i = j
		case c == '[':
			j := strings.Index(sel[i:], "]") + i
			if j < i {
				return false, sp
			}
			if !matchAttr(sel[i+1:j], e) {
				return false, sp
			}
			sp[1]++
			i = j + 1
		case c == ':':
			if strings.HasPrefix(sel[i:], "::") {
				return false, sp
			}
			j := i + 1
			for j < len(sel) && (isIdent(sel[j])) {
				j++
			}
			name := sel[i+1 : j]
			args := ""
			if j < len(sel) && sel[j] == '(' {
				depth, k := 1, j+1
				for ; k < len(sel) && depth > 0; k++ {
					switch sel[k] {
					case '(':
						depth++
					case ')':
						depth--
					}
				}
				args = sel[j+1 : k-1]
				j = k
			}
			switch name {
			case "root":
				if !root {
					return false, sp
				}
				sp[1]++
			case "where", "not", "is":
				any, best := false, spec{}
				for _, a := range splitTop(args, ',') {
					ok, s := matchCompound(strings.TrimSpace(a), e, root)
					any = any || ok
					if s.n() > best.n() {
						best = s
					}
				}
				if name == "not" {
					if any {
						return false, sp
					}
					sp[0] += best[0]
					sp[1] += best[1]
					sp[2] += best[2]
				} else {
					if !any {
						return false, sp
					}
					if name == "is" {
						sp[0] += best[0]
						sp[1] += best[1]
						sp[2] += best[2]
					}
				}
			default:
				return false, sp // a state or a position: not the element at rest
			}
			i = j
		case isIdent(c):
			j := i
			for j < len(sel) && isIdent(sel[j]) {
				j++
			}
			if sel[i:j] != e.tag {
				return false, sp
			}
			sp[2]++
			i = j
		default:
			return false, sp
		}
	}
	return true, sp
}

func isIdent(c byte) bool {
	return c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func matchAttr(a string, e cssEl) bool {
	k, v, has := strings.Cut(a, "=")
	k = strings.TrimSpace(k)
	got, present := e.attrs[k]
	if !has {
		return present
	}
	v = strings.Trim(strings.TrimSpace(v), `"'`)
	return present && got == v
}

// matchSelector matches a complex selector against e, whose ancestors are given nearest first.
func matchSelector(sel string, e cssEl, ancestors []cssEl) (bool, spec) {
	parts := splitCombinators(sel)
	if len(parts) == 0 {
		return false, spec{}
	}
	ok, sp := matchCompound(parts[len(parts)-1], e, e.tag == "html")
	if !ok {
		return false, sp
	}
	at := 0
	for k := len(parts) - 2; k >= 0; k-- {
		found := false
		for ; at < len(ancestors); at++ {
			if ok, s := matchCompound(parts[k], ancestors[at], ancestors[at].tag == "html"); ok {
				sp[0] += s[0]
				sp[1] += s[1]
				sp[2] += s[2]
				found = true
				at++
				break
			}
		}
		if !found {
			return false, sp
		}
	}
	return true, sp
}

// valueAt returns the value of prop for e at a window width of w px, as the cascade decides it ("" when no rule sets it).
// A rule inside @container is taken to see a container as wide as the window; valueIn gives the container its own width.
func valueAt(rules []cssRule, prop string, e cssEl, ancestors []cssEl, w int) string {
	return valueIn(rules, prop, e, ancestors, w, w)
}

// valueIn is valueAt with a window width of w px and a query container (of the rules inside @container) of cw px.
func valueIn(rules []cssRule, prop string, e cssEl, ancestors []cssEl, w, cw int) string {
	type win struct {
		imp   bool
		sp    int
		order int
		val   string
	}
	var best *win
	for _, r := range rules {
		if (r.minW != 0 && w < r.minW) || (r.maxW != 0 && w > r.maxW) {
			continue
		}
		if (r.cMinW != 0 && cw < r.cMinW) || (r.cMaxW != 0 && cw > r.cMaxW) {
			continue
		}
		ok, sp := matchSelector(r.sel, e, ancestors)
		if !ok {
			continue
		}
		for _, d := range r.decls {
			if d.prop != prop {
				continue
			}
			c := win{d.important, sp.n(), r.order, d.val}
			if best == nil || (c.imp != best.imp && c.imp) ||
				(c.imp == best.imp && (c.sp > best.sp || (c.sp == best.sp && c.order > best.order))) {
				cc := c
				best = &cc
			}
		}
	}
	if best == nil {
		return ""
	}
	return best.val
}

func loadSheet(t *testing.T) []cssRule {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("static", "minion.css"))
	if err != nil {
		t.Fatal(err)
	}
	return parseCSS(t, string(b))
}

var scripted = []cssEl{el("html", "js")}

// The cascade evaluator itself: later rules of equal specificity win, a more
// specific rule wins over a later one, and the media bounds are inclusive.
func TestCascadeEvaluator(t *testing.T) {
	rules := parseCSS(t, `
.a { display: none; }
.b, button { display: flex; }
.a.b { color: red; }
.b { color: blue; }
@media (max-width: 959px) { .a { display: block; } }
@media (min-width: 960px) { .x { display: grid; } }
.js .c { display: inline; } .c:hover { display: none; } .c::before { display: none; }
input:where(:not([type="radio"], [type="hidden"])) { border: 1px solid red; }
input[type="number"] { border: 0; }
`)
	both := el("div", "a b")
	for _, c := range []struct {
		prop string
		e    cssEl
		anc  []cssEl
		w    int
		want string
	}{
		{"display", both, nil, 1000, "flex"}, // .b is later than .a, same specificity
		{"color", both, nil, 1000, "red"},    // .a.b is more specific than the later .b
		{"display", both, nil, 959, "block"}, // the media rule is the last one
		{"display", both, nil, 960, "flex"},  // outside the media bound
		{"display", el("div", "x"), nil, 960, "grid"},
		{"display", el("div", "x"), nil, 959, ""},
		{"display", el("div", "c"), nil, 500, ""},            // needs the .js ancestor
		{"display", el("div", "c"), scripted, 500, "inline"}, // :hover and ::before never match
		{"border", el("input", "", "type", "text"), nil, 500, "1px solid red"},
		{"border", el("input", "", "type", "radio"), nil, 500, ""},
		{"border", el("input", ""), nil, 500, "1px solid red"},       // no type attribute: a text field
		{"border", el("input", "", "type", "number"), nil, 500, "0"}, // :where() adds no specificity
	} {
		if got := valueAt(rules, c.prop, c.e, c.anc, c.w); got != c.want {
			t.Errorf("%s of %+v at %dpx = %q, want %q", c.prop, c.e, c.w, got, c.want)
		}
	}
}

// @container rules see the container width given to valueIn, not the window,
// and keep the cascade order and media bounds of the sheet around them.
func TestCascadeEvaluatorContainerQueries(t *testing.T) {
	rules := parseCSS(t, `
.t { display: table; }
@container (max-width: 799px) { .t { display: block; } }
@media (max-width: 499px) { @container (min-width: 300px) { .t { display: grid; } } }
`)
	for _, c := range []struct {
		w, cw int
		want  string
	}{
		{1600, 800, "table"}, // a wide container in a wide window
		{1600, 799, "block"}, // a narrow container in a wide window (beside a panel)
		{799, 799, "block"},
		{499, 400, "grid"},  // both bounds hold
		{499, 299, "block"}, // the container is below the inner min-width
		{500, 400, "block"}, // the window is outside the media bound
	} {
		if got := valueIn(rules, "display", el("div", "t"), nil, c.w, c.cw); got != c.want {
			t.Errorf("display at window %dpx, container %dpx = %q, want %q", c.w, c.cw, got, c.want)
		}
	}
	if got := valueAt(rules, "display", el("div", "t"), nil, 700); got != "block" {
		t.Errorf("valueAt takes the container as wide as the window: got %q at 700px", got)
	}
}

// The Menu button belongs to the narrow layouts only: with the left rail
// permanent (960px and up) it must not be shown, and the Close button of the
// rail is a narrow control as well.
func TestMenuButtonShowsOnlyWhereTheRailIsAnOverlay(t *testing.T) {
	rules := loadSheet(t)
	menu := el("button", "btn btn-secondary menu-btn", "type", "button")
	closeBtn := el("button", "rail-close", "type", "button")
	for _, w := range []int{1920, 1280, 960} {
		if d := valueAt(rules, "display", menu, scripted, w); d != "none" {
			t.Errorf("the Menu button has display %q at %dpx, want none (the rail is permanent)", d, w)
		}
		if d := valueAt(rules, "display", closeBtn, scripted, w); d != "none" {
			t.Errorf("the rail Close button has display %q at %dpx, want none", d, w)
		}
	}
	for _, w := range []int{959, 640, 320} {
		if d := valueAt(rules, "display", menu, scripted, w); d == "none" || d == "" {
			t.Errorf("the Menu button has display %q at %dpx, want it shown", d, w)
		}
		if d := valueAt(rules, "display", closeBtn, scripted, w); d == "none" || d == "" {
			t.Errorf("the rail Close button has display %q at %dpx, want it shown", d, w)
		}
	}
}

// An open session pane is docked in the grid from 1280px and a modal drawer (fixed,
// with a scrim) below, down to 320px: never back in the normal flow below the page,
// where the person who chose Details sees nothing happen.
func TestOpenSessionPaneIsADrawerBelowTheDockedWidth(t *testing.T) {
	rules := loadSheet(t)
	pane := el("aside", "session-pane open")
	head := el("div", "session-pane-head")
	scrim := el("div", "pane-scrim open")
	for _, w := range []int{320, 375, 768, 959, 960, 1279} {
		if p := valueAt(rules, "position", pane, scripted, w); p != "fixed" {
			t.Errorf("the open pane has position %q at %dpx, want fixed (a drawer)", p, w)
		}
		if d := valueAt(rules, "display", pane, scripted, w); d == "none" {
			t.Errorf("the open pane is not displayed at %dpx", w)
		}
		if d := valueAt(rules, "display", scrim, scripted, w); d != "block" {
			t.Errorf("the scrim of the open drawer has display %q at %dpx, want block", d, w)
		}
		if p := valueAt(rules, "position", scrim, scripted, w); p != "fixed" {
			t.Errorf("the scrim has position %q at %dpx, want fixed", p, w)
		}
		vz, e1 := strconv.Atoi(valueAt(rules, "z-index", scrim, scripted, w))
		pz, e2 := strconv.Atoi(valueAt(rules, "z-index", pane, scripted, w))
		if e1 != nil || e2 != nil || pz <= vz {
			t.Errorf("at %dpx the drawer (z-index %d) must stand above its scrim (%d)", w, pz, vz)
		}
		if p := valueAt(rules, "position", head, append([]cssEl{pane}, scripted...), w); p != "sticky" {
			t.Errorf("the drawer head has position %q at %dpx, want sticky so Close stays in view", p, w)
		}
	}
	for _, w := range []int{1280, 1920} {
		if p := valueAt(rules, "position", pane, scripted, w); p == "fixed" || p == "absolute" {
			t.Errorf("the docked pane has position %q at %dpx, want it in the grid", p, w)
		}
		if d := valueAt(rules, "display", scrim, scripted, w); d != "none" {
			t.Errorf("the scrim has display %q at %dpx, want none while the pane is docked", d, w)
		}
	}
	// Closed with a script: not displayed; without a script (no .js): shown in the flow.
	if d := valueAt(rules, "display", el("aside", "session-pane"), scripted, 320); d != "none" {
		t.Errorf("a closed pane has display %q, want none", d)
	}
	if d := valueAt(rules, "display", el("aside", "session-pane"), nil, 320); d == "none" {
		t.Error("without a script the pane must stay visible in the flow")
	}
}

// A fixed drawer anchored at right:0 must fit the LAYOUT viewport, which is the window
// less a classic scrollbar gutter (15 to 17px; a 320px window has a 305px layout
// viewport). A width in vw counts the gutter: min(352px, 100vw) is 320px in a 305px
// viewport and the drawer's left edge lands at x=-15, clipping its content (seen in the
// Shared browser at 320x800). A percentage of a fixed element refers to the layout
// viewport. This evaluates the cascaded width of the real rule; it models the
// geometry, it is not a browser (the real bounding box is checked there).
func TestOpenSessionPaneFitsTheLayoutViewportWithAScrollbarGutter(t *testing.T) {
	rules := loadSheet(t)
	pane := el("aside", "session-pane open")
	declared := regexp.MustCompile(`--pane-w:\s*(\d+)px`).FindStringSubmatch(loadCSS(t))
	if declared == nil {
		t.Fatal("no --pane-w token")
	}
	paneWidth, _ := strconv.Atoi(declared[1])
	for _, w := range []int{320, 360, 375, 600, 768, 959, 1000, 1279} {
		for _, gutter := range []int{0, 15, 17} {
			layout := w - gutter
			width := valueAt(rules, "width", pane, scripted, w)
			right := valueAt(rules, "right", pane, scripted, w)
			if right != "0" && right != "0px" {
				t.Fatalf("the open pane has right %q at %dpx, want 0", right, w)
			}
			px := evalWidth(t, width, paneWidth, w, layout)
			if left := layout - px; left < 0 {
				t.Errorf("at %dpx with a %dpx scrollbar gutter the drawer is %dpx wide in a %dpx layout viewport: its left edge is at x=%d (width %q)", w, gutter, px, layout, left, width)
			}
			if w <= paneWidth+gutter && px != layout {
				t.Errorf("at %dpx (gutter %d) a narrow drawer should fill the layout viewport (%dpx), got %dpx", w, gutter, layout, px)
			}
			if w > paneWidth+gutter && px != paneWidth {
				t.Errorf("at %dpx (gutter %d) the drawer should keep its %dpx width, got %dpx", w, gutter, paneWidth, px)
			}
		}
	}
}

func loadCSS(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("static", "minion.css"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// evalWidth resolves width: min(<a>, <b>) (or one length) for a fixed element: px as
// is, var(--pane-w) as the token, vw against the window width (gutter included) and
// % against the layout viewport.
func evalWidth(t *testing.T, v string, paneW, window, layout int) int {
	t.Helper()
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "min(") && strings.HasSuffix(v, ")") {
		best := -1
		for _, part := range strings.Split(v[4:len(v)-1], ",") {
			if n := evalWidth(t, part, paneW, window, layout); best < 0 || n < best {
				best = n
			}
		}
		return best
	}
	switch {
	case v == "var(--pane-w)":
		return paneW
	case strings.HasSuffix(v, "vw"):
		n, _ := strconv.Atoi(strings.TrimSuffix(v, "vw"))
		return window * n / 100
	case strings.HasSuffix(v, "%"):
		n, _ := strconv.Atoi(strings.TrimSuffix(v, "%"))
		return layout * n / 100
	case strings.HasSuffix(v, "px"):
		n, _ := strconv.Atoi(strings.TrimSuffix(v, "px"))
		return n
	}
	t.Fatalf("cannot evaluate the width %q", v)
	return 0
}

// Every editable control type takes the boundary token in both themes (the token
// itself is switched by the theme), and the controls that are not editable
// (checkbox, radio, hidden, buttons) are left to the browser.
func TestEveryEditableControlGetsTheInputBoundary(t *testing.T) {
	rules := loadSheet(t)
	editable := []string{"text", "password", "email", "search", "url", "tel", "number", "date", "time", "datetime-local", "month", "week", "made-up-type"}
	for _, ty := range editable {
		for _, w := range []int{320, 1280} {
			if b := valueAt(rules, "border", el("input", "", "type", ty), nil, w); !strings.Contains(b, "var(--input-border)") {
				t.Errorf("input type=%s has border %q at %dpx, want the --input-border boundary", ty, b, w)
			}
		}
	}
	if b := valueAt(rules, "border", el("input", ""), nil, 1280); !strings.Contains(b, "var(--input-border)") {
		t.Errorf("an input without a type (a text field) has border %q", b)
	}
	for _, tag := range []string{"select", "textarea"} {
		if b := valueAt(rules, "border", el(tag, ""), nil, 1280); !strings.Contains(b, "var(--input-border)") {
			t.Errorf("%s has border %q, want the --input-border boundary", tag, b)
		}
	}
	for _, ty := range []string{"checkbox", "radio", "hidden", "submit", "button", "file"} {
		if b := valueAt(rules, "border", el("input", "", "type", ty), nil, 1280); strings.Contains(b, "--input-border") {
			t.Errorf("input type=%s is not an editable text control but got the field border %q", ty, b)
		}
	}
	// A readonly or invalid field keeps its own look (the type list adds no specificity).
	if c := valueAt(rules, "border-color", el("input", "", "type", "text", "aria-invalid", "true"), nil, 1280); c != "var(--danger)" {
		t.Errorf("an invalid field has border-color %q, want var(--danger)", c)
	}
	if bg := valueAt(rules, "background", el("input", "", "type", "text", "readonly", ""), nil, 1280); bg != "var(--surface-subtle)" {
		t.Errorf("a readonly field has background %q, want var(--surface-subtle)", bg)
	}
	// The decorative dividers keep the quiet border token.
	if b := valueAt(rules, "border", el("div", "panel"), nil, 1280); !strings.Contains(b, "var(--border)") {
		t.Errorf("a panel has border %q, want the decorative --border", b)
	}
	// Mobile hit targets: 44px for fields from the control-height token, also for the theme select.
	if h := valueAt(rules, "--control-h", el("html", "js"), nil, 320); h != "44px" {
		t.Errorf("--control-h is %q at 320px, want 44px", h)
	}
	if h := valueAt(rules, "min-height", el("select", "", "data-theme-select", ""), []cssEl{el("label", "theme-picker")}, 320); h != "44px" {
		t.Errorf("the theme select has min-height %q at 320px, want 44px", h)
	}
}

// Every input type that the templates use is either an editable text control
// (covered by the boundary rule) or one of the controls the rule leaves alone: a
// new type in a template makes this test say which of the two it is.
func TestTemplateInputTypesAreClassified(t *testing.T) {
	left := map[string]bool{"checkbox": true, "radio": true, "hidden": true, "button": true, "submit": true, "reset": true, "image": true, "file": true, "range": true, "color": true}
	editable := map[string]bool{"text": true, "password": true, "email": true, "search": true, "url": true, "tel": true, "number": true,
		"date": true, "time": true, "datetime-local": true, "month": true, "week": true}
	files, err := filepath.Glob(filepath.Join("templates", "*.html"))
	if err != nil || len(files) == 0 {
		t.Fatalf("templates: %v %v", files, err)
	}
	inputTag := regexp.MustCompile(`<input\b[^>]*>`)
	typeAttr := regexp.MustCompile(`\btype="([^"]*)"`)
	branch := regexp.MustCompile(`\}\}([a-z-]+)\{\{`)
	rules := loadSheet(t)
	seen := map[string]int{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, tag := range inputTag.FindAllString(string(b), -1) {
			types := []string{"text"} // no type attribute: a text field
			if m := typeAttr.FindStringSubmatch(tag); m != nil {
				types = []string{m[1]}
				if strings.Contains(m[1], "{{") { // {{if .Secret}}password{{else}}text{{end}}: every branch is a type
					types = nil
					for _, br := range branch.FindAllStringSubmatch(m[1], -1) {
						types = append(types, br[1])
					}
					if len(types) == 0 {
						t.Errorf("%s: an input whose type is computed cannot be checked: %s", f, tag)
					}
				}
			}
			for _, ty := range types {
				seen[ty]++
				switch {
				case left[ty]:
				case editable[ty]:
					if b := valueAt(rules, "border", el("input", "", "type", ty), nil, 1280); !strings.Contains(b, "var(--input-border)") {
						t.Errorf("%s: input type=%s has border %q", f, ty, b)
					}
				default:
					t.Errorf("%s: input type=%q is neither an editable text control nor a known non-text control; style it or classify it here", f, ty)
				}
			}
		}
	}
	if seen["text"] == 0 || seen["password"] == 0 {
		t.Errorf("the scan found no text or password inputs (%v): the pattern is wrong", seen)
	}
}

// splitCombinators splits a complex selector into its compound selectors at the
// descendant and child combinators outside parentheses and brackets.
func splitCombinators(sel string) []string {
	var out []string
	depth, start := 0, 0
	flush := func(end int) {
		if p := strings.TrimSpace(sel[start:end]); p != "" {
			out = append(out, p)
		}
	}
	for i := 0; i < len(sel); i++ {
		switch c := sel[i]; {
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case depth == 0 && (c == ' ' || c == '>'):
			flush(i)
			start = i + 1
		}
	}
	flush(len(sel))
	return out
}

// A96: the session table stacks as cards when its own box (the container
// .session-table-wrap, not the window) is below 1240px: the rail and the inspector
// panel take from the window, so a viewport breakpoint let the nine-column table
// overflow. In the cards empty state-detail cells are hidden, but a full-width
// empty-list cell (also class "empty") stays visible; Source is shown at every
// width; details wrap. The harness Name cell follows the same rules and wraps like
// Activity. In the cards the column header of a sortable table (with the script
// that makes its sort buttons) is the sort bar, at every window width; any other
// header is out of sight and out of the Tab order.
func TestSessionTableDetailCellsAcrossWidths(t *testing.T) {
	rules := loadSheet(t)
	table := []cssEl{el("table", "rtable session-table"), el("div", "table-wrap session-table-wrap")}
	emptyList := el("td", "empty")
	emptyDetail := el("td", "col-source cell-nowrap empty")
	source := el("td", "col-source cell-nowrap muted")
	name := el("td", "col-name")
	emptyName := el("td", "col-name empty")
	thead := el("thead", "")
	sortableNoJS := []cssEl{el("table", "rtable session-table", "data-sortable", ""), el("div", "table-wrap session-table-wrap")}
	sortable := append(append([]cssEl{}, sortableNoJS...), scripted...)
	// window width, container width: the phone, the drawer-rail tablet, a 1440px desktop
	// beside the rail (1127px of table, the review measurement) and a wide window with
	// the inspector open.
	cards := [][2]int{{320, 288}, {390, 358}, {639, 607}, {768, 736}, {1024, 990}, {1279, 960}, {1440, 1127}, {1920, 1160}, {2050, 1161}, {1600, 1239}}
	for _, c := range cards {
		w, cw := c[0], c[1]
		if d := valueIn(rules, "display", emptyList, table, w, cw); d == "none" {
			t.Errorf("the empty-list cell is hidden at %dpx (container %dpx)", w, cw)
		}
		if d := valueIn(rules, "display", emptyDetail, table, w, cw); d != "none" {
			t.Errorf("an empty detail cell has display %q at %dpx (container %dpx), want none", d, w, cw)
		}
		if d := valueIn(rules, "display", emptyName, table, w, cw); d != "none" {
			t.Errorf("an empty Name cell has display %q at %dpx (container %dpx), want none", d, w, cw)
		}
		if d := valueIn(rules, "display", name, table, w, cw); d != "block" {
			t.Errorf("a Name cell has display %q at %dpx (container %dpx), want block (a card field)", d, w, cw)
		}
		if mw := valueIn(rules, "max-width", name, table, w, cw); mw != "none" {
			t.Errorf("a Name cell has max-width %q at %dpx (container %dpx), want none in the card layout", mw, w, cw)
		}
		if d := valueIn(rules, "display", el("tr", ""), table, w, cw); d != "block" {
			t.Errorf("a session row has display %q at %dpx (container %dpx), want block (card)", d, w, cw)
		}
		if ws := valueIn(rules, "white-space", source, table, w, cw); ws != "normal" {
			t.Errorf("white-space of a detail cell at %dpx (container %dpx) = %q, want normal", w, cw, ws)
		}
		// Without sort buttons the clipped header must not hold the focus: hidden, it leaves the Tab order.
		if v := valueIn(rules, "visibility", thead, table, w, cw); v != "hidden" {
			t.Errorf("the column header has visibility %q at %dpx (container %dpx), want hidden in the cards", v, w, cw)
		}
		if v := valueIn(rules, "visibility", thead, sortableNoJS, w, cw); v != "hidden" {
			t.Errorf("the header of a sortable table without the script has visibility %q at %dpx (container %dpx), want hidden", v, w, cw)
		}
		// A sortable table keeps sorting in the cards: its header is the sort bar.
		checkSortBar(t, rules, sortable, w, cw)
	}
	// From a 1240px container the Name is a table column: shown even when empty (the
	// column stays aligned), 14ch to 28ch wide and wrapping, never clipped to one line;
	// the header is visible and its sort buttons reachable.
	for _, c := range [][2]int{{1560, 1240}, {1920, 1600}, {2560, 2200}} {
		w, cw := c[0], c[1]
		if d := valueIn(rules, "display", el("tr", ""), table, w, cw); d != "" {
			t.Errorf("a session row has display %q at %dpx (container %dpx), want table columns", d, w, cw)
		}
		if v := valueIn(rules, "visibility", thead, table, w, cw); v == "hidden" {
			t.Errorf("the column header is hidden at %dpx (container %dpx)", w, cw)
		}
		if d := valueIn(rules, "display", el("tr", ""), append([]cssEl{el("thead", "")}, sortable...), w, cw); d == "flex" {
			t.Errorf("the header row of a sortable table is a sort bar at container %dpx, where the table has columns", cw)
		}
		if d := valueIn(rules, "display", emptyName, table, w, cw); d == "none" {
			t.Errorf("an empty Name cell is hidden at container %dpx, where the table has columns", cw)
		}
		if d := valueIn(rules, "display", emptyDetail, table, w, cw); d == "none" {
			t.Errorf("an empty detail cell is hidden at container %dpx, where the table has columns", cw)
		}
		if mw := valueIn(rules, "max-width", name, table, w, cw); mw != "28ch" {
			t.Errorf("a Name cell has max-width %q at container %dpx, want 28ch", mw, cw)
		}
		if mw := valueIn(rules, "min-width", name, table, w, cw); mw != "14ch" {
			t.Errorf("a Name cell has min-width %q at container %dpx, want 14ch (never squeezed)", mw, cw)
		}
		if ws := valueIn(rules, "white-space", name, table, w, cw); ws == "nowrap" {
			t.Errorf("a Name cell does not wrap at container %dpx", cw)
		}
		if ov := valueIn(rules, "overflow", name, table, w, cw); ov == "hidden" {
			t.Errorf("a Name cell is clipped at container %dpx", cw)
		}
		if ws := valueIn(rules, "white-space", source, table, w, cw); ws != "nowrap" {
			t.Errorf("white-space of a detail cell at container %dpx = %q, want nowrap", cw, ws)
		}
	}
	for _, w := range []int{390, 768, 1024, 1279, 1280, 1920} {
		if d := valueAt(rules, "display", source, table, w); d == "none" {
			t.Errorf("the Source cell is hidden at %dpx", w)
		}
	}
}

// checkSortBar: in the card layout the header of a sortable session table (ancestors:
// the table, its wrapper, the scripted html) is a visible, wrapping bar of the sort
// buttons, as a phone shows it: only the sortable headers stay, and it is not
// clipped, so the buttons are in the Tab order with their focus ring.
func checkSortBar(t *testing.T, rules []cssRule, table []cssEl, w, cw int) {
	t.Helper()
	thead := el("thead", "")
	inHead := append([]cssEl{thead}, table...)
	row := append([]cssEl{el("tr", "")}, inHead...)
	if v := valueIn(rules, "visibility", thead, table, w, cw); v != "visible" {
		t.Errorf("the sort bar has visibility %q at %dpx (container %dpx), want visible", v, w, cw)
	}
	if c := valueIn(rules, "clip", thead, table, w, cw); c != "auto" {
		t.Errorf("the sort bar is clipped (%q) at %dpx (container %dpx)", c, w, cw)
	}
	if p := valueIn(rules, "position", thead, table, w, cw); p == "absolute" {
		t.Errorf("the sort bar is position:absolute at %dpx (container %dpx)", w, cw)
	}
	if d := valueIn(rules, "display", el("tr", ""), inHead, w, cw); d != "flex" {
		t.Errorf("the sort bar row has display %q at %dpx (container %dpx), want flex", d, w, cw)
	}
	if d := valueIn(rules, "display", el("th", "", "data-sort", "text"), row, w, cw); d == "none" {
		t.Errorf("a sort header is hidden in the sort bar at %dpx (container %dpx)", w, cw)
	}
	if d := valueIn(rules, "display", el("th", ""), row, w, cw); d != "none" {
		t.Errorf("a header without sorting has display %q in the sort bar at %dpx (container %dpx), want none", d, w, cw)
	}
}

// A96 review: with the Owner column (All users) the table has ten columns and
// needs about 1220px, so it stays a card list below a 1320px container; from
// there it has columns again. Without the Owner column the bound stays at 1240px.
func TestSessionTableWithOwnerCardsBelow1320(t *testing.T) {
	rules := loadSheet(t)
	wrap := el("div", "table-wrap session-table-wrap")
	owner := []cssEl{el("table", "rtable session-table has-owner"), wrap}
	plain := []cssEl{el("table", "rtable session-table"), wrap}
	row, name, thead := el("tr", ""), el("td", "col-name"), el("thead", "")
	ownerSortable := append([]cssEl{el("table", "rtable session-table has-owner", "data-sortable", ""), wrap}, scripted...)
	for _, cw := range []int{358, 1127, 1161, 1239, 1240, 1300, 1319} {
		w := cw + 400
		if d := valueIn(rules, "display", row, owner, w, cw); d != "block" {
			t.Errorf("a session row with the Owner column has display %q at container %dpx, want block (card)", d, cw)
		}
		if v := valueIn(rules, "visibility", thead, owner, w, cw); v != "hidden" {
			t.Errorf("the column header with the Owner column has visibility %q at container %dpx, want hidden", v, cw)
		}
		checkSortBar(t, rules, ownerSortable, w, cw)
		if d := valueIn(rules, "display", el("td", "col-name empty"), owner, w, cw); d != "none" {
			t.Errorf("an empty Name card field has display %q at container %dpx, want none", d, cw)
		}
		if mw := valueIn(rules, "min-width", name, owner, w, cw); mw != "0" {
			t.Errorf("a Name card field has min-width %q at container %dpx, want 0", mw, cw)
		}
		if mw := valueIn(rules, "max-width", name, owner, w, cw); mw != "none" {
			t.Errorf("a Name card field has max-width %q at container %dpx, want none", mw, cw)
		}
	}
	if d := valueIn(rules, "display", row, owner, 1720, 1320); d != "" {
		t.Errorf("a session row with the Owner column has display %q at container 1320px, want table columns", d)
	}
	if v := valueIn(rules, "visibility", thead, owner, 1720, 1320); v == "hidden" {
		t.Errorf("the column header with the Owner column is hidden at container 1320px")
	}
	if mw := valueIn(rules, "min-width", name, owner, 1720, 1320); mw != "14ch" {
		t.Errorf("the Name column has min-width %q at container 1320px, want 14ch", mw)
	}
	if d := valueIn(rules, "display", row, plain, 1700, 1300); d != "" {
		t.Errorf("a session row without the Owner column has display %q at container 1300px, want table columns", d)
	}
}

// The session table's cards follow its own box: the wrapper of every session
// table is the query container, and no window breakpoint of the session table is
// left (it could not know about the rail or the inspector panel).
func TestSessionTableCardsFollowTheirContainer(t *testing.T) {
	rules := loadSheet(t)
	wrap := el("div", "table-wrap session-table-wrap")
	if got := valueAt(rules, "container-type", wrap, nil, 1440); got != "inline-size" {
		t.Errorf("container-type of the session table wrapper = %q, want inline-size", got)
	}
	if got := valueAt(rules, "container-type", el("div", "table-wrap"), nil, 1440); got != "" {
		t.Errorf("every table wrapper is a size container (%q): only the session table's should be", got)
	}
	if got := valueAt(rules, "display", wrap, nil, 1440); got != "" {
		t.Errorf("the session table wrapper has display %q: it must stay a full-width block (a size container does not size from its content)", got)
	}
	for _, r := range rules {
		if strings.Contains(r.sel, "session-table") && (r.minW != 0 || r.maxW != 0) && r.cMaxW == 0 && r.cMinW == 0 {
			for _, d := range r.decls {
				if d.prop == "display" || d.prop == "visibility" || d.prop == "position" {
					t.Errorf("%q sets %s in a window media query (%d-%d px): the session table layout follows its container", r.sel, d.prop, r.minW, r.maxW)
				}
			}
		}
	}
	for _, name := range []string{"_lists.html", "sessions.html"} {
		b, err := os.ReadFile(filepath.Join("templates", name))
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		if n, wrapped := strings.Count(src, `<table class="rtable session-table`), strings.Count(src, `<div class="table-wrap session-table-wrap"><table class="rtable session-table`); n != wrapped {
			t.Errorf("%s: %d session tables, %d inside a session-table-wrap", name, n, wrapped)
		}
	}
}
