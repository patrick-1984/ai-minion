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

// Desktop Workers stay out of every Hub page that builds a view of enrolled
// Workers from workers_list (Usage filters, Harnesses, update queues, key
// bindings, the Worker page); only the Workers and Sessions lists ask for
// them and list them apart (review finding 11).
func TestHubPagesLeaveDesktopWorkersOutOfEnrolledViews(t *testing.T) {
	desk := ops.WorkerInfo{ID: "019a0000-0000-7000-8000-0000000000d1", Name: "root-rdp-desktop-example", Owner: "root", Kind: ops.WorkerKindDesktop,
		Desktop: &ops.WorkerDesktop{State: ops.RDPDesktopSignInNeeded, Address: "desktop.example:3389"}}
	real := ops.WorkerInfo{ID: "w1", Name: "laptop", Owner: "root", Kind: ops.WorkerKindPrivate, Online: true}
	api := &fakeAPI{workers: ops.WorkersListResult{Workers: []ops.WorkerInfo{real, desk}}, sessions: `{"sessions":[]}`}
	c := NewHandlerCaller(api.handler())
	var list ops.WorkersListResult
	if err := c.CallOp(sourceRequest(t), ops.OpWorkersList, ops.WorkersListArgs{All: true}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Workers) != 1 || list.Workers[0].ID != "w1" {
		t.Fatalf("an enrolled-Worker view received %+v", list.Workers)
	}
	d, err := NewHandlerSource(c).Snapshot(sourceRequest(t), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Workers) != 1 || len(d.Desktops) != 1 || d.Desktops[0].ID != desk.ID {
		t.Fatalf("the Workers list lost or merged the desktop Worker: %+v %+v", d.Workers, d.Desktops)
	}
}
