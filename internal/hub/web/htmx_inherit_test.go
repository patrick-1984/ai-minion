package web

import (
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// htmxInheritProblems lists the elements of page that make their own htmx
// request inside an element whose hx-disabled-elt is relative ("find ...",
// "closest ...") and passed down to them: htmx resolves that selector from
// the inner element and reports that it matched nothing.
func htmxInheritProblems(t *testing.T, page string) []string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	attr := func(n *html.Node, k string) (string, bool) {
		for _, a := range n.Attr {
			if a.Key == k {
				return a.Val, true
			}
		}
		return "", false
	}
	var out []string
	var walk func(n *html.Node, inherited string)
	walk = func(n *html.Node, inherited string) {
		if n.Type == html.ElementNode {
			_, req := attr(n, "hx-post")
			if _, get := attr(n, "hx-get"); get {
				req = true
			}
			own, has := attr(n, "hx-disabled-elt")
			if req && inherited != "" && !has {
				id, _ := attr(n, "id")
				out = append(out, n.Data+"#"+id+" inherits hx-disabled-elt="+inherited)
			}
			if has {
				inherited = ""
				if strings.HasPrefix(own, "find ") || strings.HasPrefix(own, "closest ") {
					inherited = own
				}
			}
			if d, ok := attr(n, "hx-disinherit"); ok && (d == "*" || strings.Contains(" "+d+" ", " hx-disabled-elt ")) {
				inherited = ""
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inherited)
		}
	}
	walk(doc, "")
	return out
}

// The Access page: the summary of Add access makes its own request inside
// the form and must not take the form's "find button[type=submit]".
func TestAccessPageHtmxDisabledEltIsNotInherited(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{{ID: "wW", Name: "work", Owner: "alice", Online: true}, {ID: "wL", Name: "linux-pc", Owner: "alice", Online: true}},
		Sessions: []SessionRow{{WorkerID: "wW", Worker: "work", Owner: "alice", Name: "wb-3", Code: "3-1"}}}
	f := newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpGrantList, grantFixture())
	connect(t, f)
	s, _ := listServer(t, d, d)
	body := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `id="grant-add-form"`, `hx-post="/access/grants/summary"`)
	if p := htmxInheritProblems(t, body); len(p) > 0 {
		t.Fatalf("%v", p)
	}
}
