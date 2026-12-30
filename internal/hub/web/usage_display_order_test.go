package web

import (
	"net/http"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

const usageDisplayOwner = "u-bob"

type usageDisplayFixture struct {
	st       *store.Store
	dir      string
	workers  []ops.WorkerInfo
	accounts []ops.UsageAccount
	bucket   string
	now      time.Time
}

func newUsageDisplayFixture(t *testing.T) *usageDisplayFixture {
	t.Helper()
	ctx := t.Context()
	f := &usageDisplayFixture{dir: t.TempDir(), now: time.Date(2026, 11, 25, 13, 30, 0, 0, time.UTC)}
	st, err := store.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.st = st
	t.Cleanup(func() { _ = f.st.Close() })
	for _, username := range []string{"alice", "bob"} {
		u := store.UserRow{ID: "u-" + username, Username: username, PasswordHash: "fixture", CreatedAt: 1, UpdatedAt: 1}
		if err := f.st.CreateUser(ctx, store.CreateUserParams{User: u, Role: "user"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		name := "fixture-" + strconv.Itoa(i+1)
		f.accounts = append(f.accounts, ops.UsageAccount{
			ID: ops.UsageID("display-order", name), Provider: "Anthropic", AuthMode: "subscription",
			NativeLabel: name + "@example.test", Source: "native-account", ObservedAt: f.now.UnixMilli(),
		})
	}
	slices.SortFunc(f.accounts, func(a, b ops.UsageAccount) int { return strings.Compare(a.ID, b.ID) })
	for i, accounts := range [][]ops.UsageAccount{f.accounts[:4], f.accounts[4:]} {
		id := "display-worker-" + strconv.Itoa(i+1)
		worker := store.WorkerRow{ID: id, Name: id, OwnerID: usageDisplayOwner, Kind: store.WorkerKindPrivate, Pub: make([]byte, 32), CreatedAt: 1}
		worker.Pub[0] = byte(i + 1)
		if err := f.st.InsertWorker(ctx, nil, worker); err != nil {
			t.Fatal(err)
		}
		f.workers = append(f.workers, ops.WorkerInfo{ID: worker.ID, Name: worker.Name, OwnerID: worker.OwnerID})
		report := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: f.now.UnixMilli(), Accounts: accounts}
		if err := f.st.SaveUsage(ctx, worker.ID, worker.OwnerID, report, f.now); err != nil {
			t.Fatal(err)
		}
	}
	b, err := f.st.SetUsageBucket(ctx, usageDisplayOwner, f.workers, ops.UsageBucketSetArgs{Action: "save", Kind: "provider", Label: "Fixture subscriptions"})
	if err != nil {
		t.Fatal(err)
	}
	f.bucket = b.ID
	_, err = f.st.SetUsageBucket(ctx, usageDisplayOwner, f.workers, ops.UsageBucketSetArgs{
		Action: "assign", Kind: "provider", BucketID: b.ID, Members: []string{f.accounts[0].ID, f.accounts[1].ID, f.accounts[2].ID, f.accounts[4].ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *usageDisplayFixture) CallOp(r *http.Request, op string, args, result any) error {
	s, _ := session.FromContext(r.Context())
	owner := s.UserID
	if s.ActAs != nil {
		owner = ""
	}
	switch op {
	case ops.OpWorkersList:
		result.(*ops.WorkersListResult).Workers = f.workers
	case ops.OpUsageBucketList:
		buckets, err := f.st.UsageBuckets(r.Context(), owner)
		result.(*ops.UsageBucketListResult).Buckets = buckets
		return err
	case ops.OpUsageList:
		out, err := f.st.ReadUsage(r.Context(), f.workers, owner, args.(ops.UsageListArgs), f.now)
		*result.(*ops.UsageListResult) = out
		return err
	case ops.OpUsageAccountSet:
		return f.st.SetUsageAccount(r.Context(), owner, f.workers, args.(ops.UsageAccountSetArgs))
	}
	return nil
}

func TestUsageAccountDisplaySettingsOnBothPages(t *testing.T) {
	f := newUsageDisplayFixture(t)
	connect(t, f)
	srv := adminServer(t)
	accountCell := func(row *html.Node) *html.Node {
		t.Helper()
		cell := find(row, func(n *html.Node) bool { return n.Data == "th" && attr(n, "scope") == "row" })
		if len(cell) != 1 {
			t.Fatalf("account row %s lacks its Account cell", attr(row, "data-key"))
		}
		return cell[0]
	}
	usagePathFor := func(view string, filtered bool) string {
		q := url.Values{}
		if view != "overview" {
			q.Set("view", view)
		}
		if filtered {
			q.Set("bucket", f.bucket)
			q.Set("worker", f.workers[0].ID)
		}
		return "/usage?" + q.Encode()
	}
	readPage := func(path, identity string, refresh bool) *html.Node {
		t.Helper()
		headers := []string{"X-Test-Session", identity}
		if refresh {
			headers = append(headers, "HX-Request", "true")
		}
		res := get(t, srv, path, headers...)
		if res.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, res.Code)
		}
		return parse(t, res.Body.String())
	}
	readRows := func(page *html.Node, view string, order ...int) []*html.Node {
		t.Helper()
		tableID, rowPrefix := "usage-accounts", "account-"
		if view == "overview" {
			tableID, rowPrefix = "usage-subscriptions", "subscription-"
		}
		tables := find(page, func(n *html.Node) bool { return attr(n, "id") == tableID })
		if len(tables) != 1 || !hasAttr(tables[0], "data-sortable") {
			t.Fatalf("%s is missing the sortable account table", view)
		}
		rows := find(tables[0], func(n *html.Node) bool { return n.Data == "tr" && hasAttr(n, "data-key") })
		if len(rows) != len(order) {
			t.Fatalf("%s returned %d account rows, want %d", view, len(rows), len(order))
		}
		for i, index := range order {
			a := f.accounts[index]
			if attr(rows[i], "data-key") != rowPrefix+a.ID {
				t.Fatalf("%s row %d = %q, want %s", view, i, attr(rows[i], "data-key"), a.NativeLabel)
			}
		}
		return rows
	}
	read := func(view, identity string, filtered bool, order ...int) []*html.Node {
		t.Helper()
		return readRows(readPage(usagePathFor(view, filtered), identity, false), view, order...)
	}
	editors := func(row *html.Node) []*html.Node {
		return find(row, func(n *html.Node) bool { return n.Data == "form" && attr(n, "action") == "/usage/account" })
	}
	formValues := func(form *html.Node) url.Values {
		values := url.Values{}
		for _, input := range find(form, func(n *html.Node) bool { return n.Data == "input" }) {
			values.Add(attr(input, "name"), attr(input, "value"))
		}
		return values
	}
	popover := func(view string, row, controls *html.Node, control string) *html.Node {
		t.Helper()
		buttons := find(controls, func(n *html.Node) bool {
			return n.Data == "button" && attr(n, "data-control") == control && !hasAttr(n, "hidden")
		})
		if len(buttons) != 1 || attr(buttons[0], "popovertarget") == "" {
			t.Fatalf("%s needs a %s button with a popover target", view, control)
		}
		target := attr(buttons[0], "popovertarget")
		panels := find(row, func(n *html.Node) bool { return attr(n, "id") == target && hasAttr(n, "popover") })
		if len(panels) != 1 {
			t.Fatalf("%s needs a popover for %s", view, control)
		}
		return panels[0]
	}
	checkAlias := func(view string, row *html.Node, index int, alias, position string) {
		t.Helper()
		cell := accountCell(row)
		if got := usageVisibleAccountText(cell); got != alias {
			t.Errorf("%s Account cell text = %q, want %q", view, got, alias)
		}
		if got := attr(cell, "data-sort-value"); got != alias {
			t.Errorf("%s Account sort value = %q, want %q", view, got, alias)
		}
		a := f.accounts[index]
		mustHave(t, text(popover(view, row, row, "details")), a.Provider, a.NativeLabel)
		editor := popover(view, row, cell, "display")
		mustHave(t, text(editor), a.Provider, a.NativeLabel)
		forms := editors(editor)
		if len(forms) != 1 {
			t.Fatalf("%s needs one account display settings form in the editor", view)
		}
		values := formValues(forms[0])
		if values.Get("account") != a.ID || values.Get("description") != alias || values.Get("description_shown") != alias || values.Has("label") || values.Get("position") != position {
			t.Errorf("%s editor settings = %v, want %s / %q / %q", view, values, a.ID, alias, position)
		}
	}
	save := func(view string, row *html.Node, index int, name, position string) {
		t.Helper()
		forms := editors(row)
		if len(forms) != 1 || attr(forms[0], "method") != "post" {
			t.Fatalf("%s needs one account display settings form on the row", view)
		}
		values := formValues(forms[0])
		if values.Get("account") != f.accounts[index].ID || !values.Has("description") || !values.Has("position") {
			t.Fatalf("%s form is missing identity or editable values: %v", view, values)
		}
		values.Set("description", name)
		values.Set("position", position)
		res := post(t, srv, attr(forms[0], "action"), userHeader, values)
		if got := res.Header().Get("HX-Redirect"); got != usagePathFor(view, true) {
			t.Fatalf("%s form redirect = %q, body = %s", view, got, res.Body.String())
		}
	}
	refresh := func(view string, page *html.Node, order ...int) []*html.Node {
		t.Helper()
		forms := find(page, func(n *html.Node) bool {
			return n.Data == "form" && hasAttr(n, "data-usage-refresh-submit") && !formValues(n).Has("account")
		})
		if len(forms) != 1 || attr(forms[0], "action") != "/usage/refresh" {
			t.Fatalf("%s needs one page Refresh form", view)
		}
		res := post(t, srv, attr(forms[0], "action"), userHeader, formValues(forms[0]))
		if res.Code != http.StatusOK || res.Header().Get("X-Usage-Refresh") != "ready" {
			t.Fatalf("%s Refresh did not request a readback: %d %q", view, res.Code, res.Body.String())
		}
		readbacks := find(page, func(n *html.Node) bool { return hasAttr(n, "data-usage-refresh") })
		if len(readbacks) != 1 || attr(readbacks[0], "hx-get") != usagePathFor(view, true) {
			t.Fatalf("%s Refresh does not preserve the view and filters", view)
		}
		return readRows(readPage(attr(readbacks[0], "hx-get"), userHeader, true), view, order...)
	}

	rows := read("overview", userHeader, true, 0, 1, 2)
	save("overview", rows[2], 2, "Fixture overview alias", "10")
	rows = read("accounts", userHeader, true, 2, 0, 1)
	checkAlias("accounts", rows[0], 2, "Fixture overview alias", "10")
	save("accounts", rows[2], 1, "Fixture account alias", "2")
	for _, view := range []string{"overview", "accounts"} {
		page := readPage(usagePathFor(view, true), userHeader, false)
		rows := readRows(page, view, 1, 2, 0)
		checkAlias(view, rows[0], 1, "Fixture account alias", "2")
		checkAlias(view, rows[1], 2, "Fixture overview alias", "10")
		mustHave(t, usageVisibleAccountText(accountCell(rows[2])), f.accounts[0].Provider, f.accounts[0].NativeLabel)
		rows = refresh(view, page, 1, 2, 0)
		checkAlias(view, rows[0], 1, "Fixture account alias", "2")
		checkAlias(view, rows[1], 2, "Fixture overview alias", "10")
		for _, identity := range []string{adminHeader, adminHeader + ":actas-bob"} {
			rows := read(view, identity, false, 0, 1, 2, 3, 4, 5)
			for i, row := range rows {
				cell := usageVisibleAccountText(accountCell(row))
				switch i {
				case 1:
					mustHave(t, cell, "Fixture account alias")
				case 2:
					mustHave(t, cell, "Fixture overview alias")
				default:
					mustHave(t, cell, f.accounts[i].Provider, f.accounts[i].NativeLabel)
				}
				forms := editors(row)
				if identity != adminHeader {
					if len(forms) != 0 {
						t.Fatalf("%s exposed account display settings while acting as another user", view)
					}
					continue
				}
				// Someone else reads the name and arranges only their own list.
				if len(forms) != 1 || !formValues(forms[0]).Has("position") || formValues(forms[0]).Has("description") || formValues(forms[0]).Has("label") {
					t.Fatalf("%s offers a name field to a person who did not set up the account", view)
				}
				mustHave(t, text(popover(view, row, accountCell(row), "display")), "Only the person who set up this account can change its name.")
			}
		}
	}
	refused := post(t, srv, "/usage/account", adminHeader+":actas-bob", url.Values{
		"for_user": {usageDisplayOwner}, "view": {"overview"}, "account": {f.accounts[1].ID},
		"description": {"Forbidden fixture alias"}, "position": {"0"},
	})
	mustHave(t, refused.Body.String(), "Account names and order are available in your own signed-in account.")
	rows = read("overview", userHeader, true, 1, 2, 0)
	checkAlias("overview", rows[0], 1, "Fixture account alias", "2")
	save("overview", rows[0], 1, "", "")
	rows = read("accounts", userHeader, true, 2, 0, 1)
	checkAlias("accounts", rows[0], 2, "Fixture overview alias", "10")
	save("accounts", rows[0], 2, "", "0")
	for _, view := range []string{"overview", "accounts"} {
		for i, row := range read(view, userHeader, true, 0, 1, 2) {
			name := usageVisibleAccountText(accountCell(row))
			mustHave(t, name, f.accounts[i].Provider, f.accounts[i].NativeLabel)
			mustNotHave(t, name, "Fixture account alias", "Fixture overview alias", "#2", "#10")
		}
	}
}

// An account form saves the name only when the person edited it there. An old
// private label is shown to everyone by its own button, and only as long as
// nobody else has seen a name of the account.
func TestUsageAccountFormOfAnOlderTab(t *testing.T) {
	f := newUsageDisplayFixture(t)
	connect(t, f)
	srv := adminServer(t)
	account := f.accounts[0].ID
	if _, err := f.st.DB().Exec(`INSERT INTO usage_account_prefs(owner_id,account_id,label,position) VALUES(?,?,'Old private label',1)`, usageDisplayOwner, account); err != nil {
		t.Fatal(err)
	}
	open := func(identity string) (url.Values, string) {
		t.Helper()
		page := parse(t, get(t, srv, "/usage?view=accounts", "X-Test-Session", identity).Body.String())
		editor := find(page, func(n *html.Node) bool { return attr(n, "id") == "usage-display-"+account })
		if len(editor) != 1 {
			t.Fatalf("%d account editors", len(editor))
		}
		values := url.Values{}
		for _, input := range find(editor[0], func(n *html.Node) bool { return n.Data == "input" }) {
			values.Add(attr(input, "name"), attr(input, "value"))
		}
		return values, text(editor[0])
	}
	submit := func(identity string, values url.Values, change ...string) string {
		t.Helper()
		form := url.Values{}
		for k, v := range values {
			form[k] = slices.Clone(v)
		}
		for i := 0; i < len(change); i += 2 {
			form.Set(change[i], change[i+1])
		}
		return post(t, srv, "/usage/account", identity, form).Body.String()
	}
	check := func(name, position string) {
		t.Helper()
		values, _ := open(userHeader)
		if values.Get("description") != name || values.Get("position") != position {
			t.Fatalf("name and order = %q / %q, want %q / %q", values.Get("description"), values.Get("position"), name, position)
		}
		page := get(t, srv, "/usage?view=accounts", "X-Test-Session", adminHeader).Body.String()
		if name != "" && !strings.Contains(page, name) || strings.Contains(page, "Old private label") && name != "Old private label" {
			t.Fatalf("another person does not see exactly the name %q", name)
		}
	}

	before, help := open(userHeader)
	mustHave(t, help, "Only you see this name now. Saving a changed name shows it to everyone who can see this account.", "Show this name to everyone")
	first := find(parse(t, get(t, srv, "/usage?view=accounts", "X-Test-Session", userHeader).Body.String()), func(n *html.Node) bool {
		return n.Data == "button" && attr(n, "type") == "submit" && strings.HasPrefix(attr(n.Parent, "action"), "/usage/account")
	})
	if len(first) == 0 || attr(first[0], "name") != "" {
		t.Fatal("Enter in a field presses the first button, which must not show the name to everyone")
	}
	if before.Get("description") != "Old private label" {
		t.Fatalf("the editor does not offer the old label: %v", before)
	}
	mustNotHave(t, get(t, srv, "/usage?view=accounts", "X-Test-Session", adminHeader).Body.String(), "Old private label")
	// A page from before the upgrade posts the label it showed.
	legacy := url.Values{"for_user": {usageDisplayOwner}, "view": {"accounts"}, "account": {account}, "label": {"Old private label"}, "position": {"3"}}
	submit(userHeader, legacy)
	mustNotHave(t, get(t, srv, "/usage?view=accounts", "X-Test-Session", adminHeader).Body.String(), "Old private label")
	mustHave(t, submit(userHeader, legacy, "label", "Renamed there"), "The Hub could not complete the request.")

	// Saving another order shows the label to nobody.
	submit(userHeader, before, "position", "4")
	mustNotHave(t, get(t, srv, "/usage?view=accounts", "X-Test-Session", adminHeader).Body.String(), "Old private label")
	if private, _ := open(userHeader); private.Get("description") != "Old private label" || private.Get("position") != "4" {
		t.Fatalf("the saved order changed the private label: %v", private)
	}
	submit(userHeader, before, "description_share", "yes")
	check("Old private label", "1")
	saved, help := open(userHeader)
	mustHave(t, help, "Everyone who can see this account sees this name.", "Only you see this order.")
	mustNotHave(t, help, "Show this name to everyone")
	submit(userHeader, saved, "description", "Team plan")
	check("Team plan", "1")
	for _, older := range []url.Values{before, saved} {
		submit(userHeader, older, "position", "6")
		check("Team plan", "6")
	}
	submit(userHeader, before, "description_share", "yes", "position", "6")
	check("Team plan", "6")
	other, help := open(adminHeader)
	mustHave(t, help, "Team plan", "Only the person who set up this account can change its name.")
	submit(adminHeader, other, "position", "9")
	check("Team plan", "6")
	current, _ := open(userHeader)
	submit(userHeader, current, "description", "")
	check("", "6")
}

func usageVisibleAccountText(node *html.Node) string {
	var parts []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if hasAttr(n, "popover") || hasAttr(n, "hidden") || slices.Contains(strings.Fields(attr(n, "class")), "sr-only") {
			return
		}
		if n.Type == html.TextNode {
			parts = append(parts, strings.Fields(n.Data)...)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.Join(parts, " ")
}

func TestUsageAccountDisplayOrderCursor(t *testing.T) {
	f := newUsageDisplayFixture(t)
	ctx := t.Context()
	positions := []int{0, 10, 2, 2, 1000000}
	for i, position := range positions {
		args := ops.UsageAccountSetArgs{AccountID: f.accounts[i].ID, Description: new("Saved fixture alias"), Position: position}
		if err := f.st.SetUsageAccount(ctx, usageDisplayOwner, f.workers, args); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.st = st
	read := func(args ops.UsageListArgs, want ...int) ops.UsageListResult {
		t.Helper()
		args.Section = "accounts"
		out, err := f.st.ReadUsage(ctx, f.workers, usageDisplayOwner, args, f.now)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Accounts) != len(want) {
			t.Fatalf("cursor %q returned %d accounts, want %d", args.After, len(out.Accounts), len(want))
		}
		for i, index := range want {
			a := f.accounts[index]
			got := out.Accounts[i]
			if got.ID != a.ID || got.NativeLabel != a.NativeLabel {
				t.Fatalf("cursor %q row %d = %s/%s, want %s/%s", args.After, i, got.ID, got.NativeLabel, a.ID, a.NativeLabel)
			}
			var position int
			var alias string
			if index < len(positions) {
				position, alias = positions[index], "Saved fixture alias"
			}
			if got.Position != position || got.Alias != alias {
				t.Fatalf("saved settings after restart for %s = %d / %q, want %d / %q", a.NativeLabel, got.Position, got.Alias, position, alias)
			}
		}
		return out
	}
	args := ops.UsageListArgs{Limit: 1, SubscriptionOnly: true}
	for i, want := range []int{2, 3, 1, 4, 0, 5} {
		out := read(args, want)
		if (out.Next != "") != (i < 5) {
			t.Fatalf("page %d next cursor = %q", i+1, out.Next)
		}
		args.After = out.Next
	}
	read(ops.UsageListArgs{WorkerID: f.workers[0].ID, BucketID: f.bucket}, 2, 1, 0)
	read(ops.UsageListArgs{After: "0000000:" + f.accounts[0].ID}, 5)
}

func TestUsageRestoreSavedAccountOrder(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if out, err := exec.CommandContext(t.Context(), node, "testdata/usage_saved_order_test.js").CombinedOutput(); err != nil {
		t.Fatalf("usage saved account order script: %v\n%s", err, out)
	}
}
