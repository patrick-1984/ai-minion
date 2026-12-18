package web

import (
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A desktop Worker is listed apart from the enrolled Workers, with its own
// state and a link to its view on RDP Desktops, and without the actions of an
// enrolled Worker (New session, Forget, Update).
func TestWorkersListShowsDesktopWorkersApart(t *testing.T) {
	desk := newDesktopRow(ops.WorkerInfo{ID: "019a0000-0000-7000-8000-0000000000d1", Name: "root-rdp-desktop-example", Owner: "root",
		Kind: ops.WorkerKindDesktop, Desktop: &ops.WorkerDesktop{State: ops.RDPDesktopUnreachable, Address: "desktop.example:3389"}})
	d := Dashboard{Workers: []WorkerRow{{ID: "019a0000-0000-7000-8000-0000000000a1", Name: "real-worker", Kind: ops.WorkerKindPrivate, Online: true}},
		Desktops: []DesktopRow{desk}}
	html, err := renderListFragment("workers_results", newFilteredView(d, false, ListFilter{}))
	if err != nil {
		t.Fatal(err)
	}
	mustHave(t, html, `data-desktop-workers`, `Desktop workers`, `href="/rdp?desktop=019a0000-0000-7000-8000-0000000000d1"`,
		`data-desktop-state="unreachable"`, `desktop.example:3389`, `real-worker`, `it runs no sessions`)
	row := html[strings.Index(html, `data-desktop-worker="`):]
	row = row[:strings.Index(row, "</tr>")]
	mustNotHave(t, row, "New session", "Forget", "Update")
	if v := newFilteredView(d, false, ListFilter{}); v.TotalWorkers != 1 || v.OnlineWorkers != 1 {
		t.Fatalf("a desktop Worker changed the Worker counts: %+v", v)
	}
	// A filter that cannot describe a desktop hides it; its name matches.
	if v := newFilteredView(d, false, ListFilter{Kind: ops.WorkerKindPrivate}); len(v.Desktops) != 0 {
		t.Fatal("a private-kind filter listed a desktop")
	}
	if v := newFilteredView(d, false, ListFilter{Query: "desktop.example"}); len(v.Desktops) != 1 || len(v.Workers) != 0 {
		t.Fatal("search by desktop address failed")
	}
	// Only desktops and no enrolled Worker: no "No workers connected" banner.
	only, err := renderListFragment("workers_results", newFilteredView(Dashboard{Desktops: []DesktopRow{desk}}, false, ListFilter{}))
	if err != nil {
		t.Fatal(err)
	}
	mustNotHave(t, only, "No workers connected")
	mustHave(t, only, "root-rdp-desktop-example")
}
