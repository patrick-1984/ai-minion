package web

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// DesktopRow is a saved RDP desktop (a Hub-hosted desktop Worker) in the
// Workers list. It is listed to its owner only and links to its view on
// RDP Desktops; it has no session, update or forget action.
type DesktopRow struct {
	ID, Name, Owner, Address string
	// State is the desktop readiness (online, offline, sign_in_needed,
	// review_certificate, unreachable); StateText and Tone show it.
	State, StateText, Tone string
	URL                    string
}

// DesktopWorkerPath is the view of one desktop Worker on RDP Desktops.
func DesktopWorkerPath(id string) string { return pathRDP + "?desktop=" + url.QueryEscape(id) }

func newDesktopRow(w ops.WorkerInfo) DesktopRow {
	row := DesktopRow{ID: w.ID, Name: w.Name, Owner: w.Owner, URL: DesktopWorkerPath(w.ID)}
	if w.Desktop != nil {
		row.State, row.Address = w.Desktop.State, w.Desktop.Address
	}
	switch row.State {
	case ops.RDPDesktopOnline:
		row.StateText, row.Tone = "online", "positive"
	case ops.RDPDesktopOffline:
		row.StateText, row.Tone = "disconnected", "neutral"
	case ops.RDPDesktopReviewCertificate:
		row.StateText, row.Tone = "review certificate", "warning"
	case ops.RDPDesktopUnreachable:
		row.StateText, row.Tone = "unreachable", "warning"
	default:
		row.StateText, row.Tone = "sign-in needed", "neutral"
	}
	return row
}

// matchDesktop applies the list filter to a desktop Worker: the search
// matches its name and address; a kind or status filter that cannot
// describe a desktop hides it.
func (f ListFilter) matchDesktop(x DesktopRow) bool {
	if f.Query != "" && !containsFold(x.Name, f.Query) && !containsFold(x.Address, f.Query) && !containsFold(x.Owner, f.Query) {
		return false
	}
	if f.Kind != "" && f.Kind != ops.WorkerKindDesktop || f.Worker != "" && f.Worker != x.ID || f.Owner != "" && f.Owner != x.Owner {
		return false
	}
	switch f.Status {
	case "online":
		return x.State == ops.RDPDesktopOnline
	case "offline":
		return x.State != ops.RDPDesktopOnline
	}
	return strings.TrimSpace(x.ID) != ""
}

// Hub pages build their views of enrolled Workers from workers_list. The
// in-process caller leaves the desktop Workers out of that list (Usage
// filters, Harnesses, update queues, key bindings, the Worker page), except
// for the Workers and Sessions lists, which ask for them with
// [withDesktops] and list them apart.
type desktopListKey struct{}

func withDesktops(ctx context.Context) context.Context {
	return context.WithValue(ctx, desktopListKey{}, true)
}

func withDesktopWorkers(ctx context.Context) bool {
	v, _ := ctx.Value(desktopListKey{}).(bool)
	return v
}

// enrolledWorkers drops the desktop Workers of a workers_list result.
func enrolledWorkers(list []ops.WorkerInfo) []ops.WorkerInfo {
	return slices.DeleteFunc(list, func(w ops.WorkerInfo) bool { return w.Desktop != nil || w.Kind == ops.WorkerKindDesktop })
}
