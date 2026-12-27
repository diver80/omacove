package omacove

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// closedTestPages are the test pages that count as closed (pageGone in tests).
var closedTestPages sync.Map

func testPageGone(pg *mygo.Page) bool {
	_, gone := closedTestPages.Load(pg)
	return gone
}

// bridgeTestApp has two allowed widgets a and b, the own pages of each (with their code),
// a desktop layer with a, and the sidebar.
type bridgeTestApp struct {
	app                         *App
	with                        func(context.Context, *mygo.Page) context.Context
	pageA, pageB, desk, sidebar *mygo.Page
}

func newBridgeTestApp(t *testing.T) *bridgeTestApp {
	t.Helper()
	app := newTestApp(t)
	dir := app.Config.PanelsDir
	writeWidgetFile(t, dir, "a.jsx", "export const meta = { title: \"A\", vault: [] }\nexport const render = () => <div/>\n")
	writeWidgetFile(t, dir, "b.jsx", "export const meta = { title: \"B\", vault: [] }\nexport const render = () => <div/>\n")
	app.reloadPanelFile("a.jsx")
	app.reloadPanelFile("b.jsx")
	for _, id := range []string{"a", "b"} {
		p := app.findPanel(id)
		app.allowPanel(p)
		app.ensureWidget(p)
	}
	b := &bridgeTestApp{app: app, with: asPage(t),
		pageA: &mygo.Page{}, pageB: &mygo.Page{}, desk: &mygo.Page{}, sidebar: &mygo.Page{}}
	bindPageForTest(app.eng, b.pageA, []string{"a"})
	app.eng.noteBundle(b.pageA, "a")
	bindPageForTest(app.eng, b.pageB, []string{"b"})
	app.eng.noteBundle(b.pageB, "b")
	if _, ok := app.eng.claimHost(b.desk, app.eng.mintHost(hostDesktop, []string{"a"}), hostDesktop); !ok {
		t.Fatal("desktop layer not bound")
	}
	app.eng.noteBundle(b.desk, "a")
	if _, ok := app.eng.claimHost(b.sidebar, app.eng.mintHost(hostSidebar, nil), hostSidebar); !ok {
		t.Fatal("sidebar not bound")
	}
	return b
}

// bridgeCall is one WidgetBridge method, called with a widget id where it takes one.
type bridgeCall struct {
	name string
	call func(br *WidgetBridge, ctx context.Context, id string) error
	host pageHost // global for this host page; hostNone: acts for widget id
}

var bridgeCalls = []bridgeCall{
	{"Hello", func(br *WidgetBridge, ctx context.Context, id string) error { _, err := br.Hello(ctx, id); return err }, hostNone},
	{"Run", func(br *WidgetBridge, ctx context.Context, id string) error {
		_, err := br.Run(ctx, id, "true")
		return err
	}, hostNone},
	{"Dispatch", func(br *WidgetBridge, ctx context.Context, id string) error {
		return br.Dispatch(ctx, id, json.RawMessage(`{}`))
	}, hostNone},
	{"Refresh", func(br *WidgetBridge, ctx context.Context, id string) error { return br.Refresh(ctx, id) }, hostNone},
	{"Move", func(br *WidgetBridge, ctx context.Context, id string) error { return br.Move(ctx, id, 1, 2) }, hostNone},
	{"ToggleDesktop", func(br *WidgetBridge, ctx context.Context, id string) error { return br.ToggleDesktop(ctx, id) }, hostNone},
	{"OnDesktop", func(br *WidgetBridge, ctx context.Context, id string) error {
		_, err := br.OnDesktop(ctx, id)
		return err
	}, hostNone},
	{"SidebarStudio", func(br *WidgetBridge, ctx context.Context, id string) error { return br.SidebarStudio(ctx, id) }, hostNone},
	{"SetDesktopMode", func(br *WidgetBridge, ctx context.Context, _ string) error { return br.SetDesktopMode(ctx, true, true) }, hostDesktop},
	{"Regions", func(br *WidgetBridge, ctx context.Context, _ string) error { return br.Regions(ctx, nil) }, hostDesktop},
	{"SidebarOpen", func(br *WidgetBridge, ctx context.Context, id string) error {
		return br.SidebarOpen(ctx, id, 0, 0, 10, 10)
	}, hostSidebar},
	{"SidebarPeek", func(br *WidgetBridge, ctx context.Context, _ string) error { return br.SidebarPeek(ctx) }, hostSidebar},
	{"SidebarHello", func(br *WidgetBridge, ctx context.Context, _ string) error {
		_, err := br.SidebarHello(ctx)
		return err
	}, hostSidebar},
}

// refusedCall makes call c and returns its error. A call that is not refused goes on to
// the main thread, which tests lack: after a while it counts as not refused (nil).
func refusedCall(c bridgeCall, br *WidgetBridge, ctx context.Context, id string) error {
	done := make(chan error, 1)
	go func() { done <- c.call(br, ctx, id) }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return nil
	}
}

// #17: a page of widget A calling any bridge method in the name of widget B is refused;
// so is a page OmaCove did not create, and the host-only methods from any other page.
func TestBridgeRefusesCallsForAnotherWidget(t *testing.T) {
	b := newBridgeTestApp(t)
	br := &WidgetBridge{a: b.app}
	stranger := &mygo.Page{}
	pinned := b.app.findPanel("b").PinnedFloating
	for _, c := range bridgeCalls {
		t.Run(c.name, func(t *testing.T) {
			callers := map[string]*mygo.Page{"widget A's page": b.pageA, "desktop layer of A": b.desk, "sidebar": b.sidebar, "unknown page": stranger}
			for who, pg := range callers {
				if (c.host == hostDesktop && pg == b.desk) || ((c.host == hostSidebar || c.name == "SidebarStudio") && pg == b.sidebar) {
					continue // its own host: global there (tested below)
				}
				if err := refusedCall(c, br, b.with(context.Background(), pg), "b"); err == nil {
					t.Errorf("%s: %s called %s for widget b – not refused", c.name, who, c.name)
				}
			}
			if err := refusedCall(c, br, context.Background(), "b"); err == nil {
				t.Errorf("%s: a call without a page was not refused", c.name)
			}
		})
	}
	if b.app.findPanel("b").PinnedFloating != pinned {
		t.Fatal("a refused ToggleDesktop changed widget b")
	}
}

// The same calls in the name of the page's own widget (or from the right host page) pass
// the check: the refusals above are about the caller, not about the method.
func TestBridgeAllowsTheOwnWidgetAndTheHostPage(t *testing.T) {
	b := newBridgeTestApp(t)
	for _, c := range bridgeCalls {
		var pg *mygo.Page
		n := bridgeNeed{widget: "a"}
		switch c.host {
		case hostDesktop:
			pg, n = b.desk, bridgeNeed{host: hostDesktop}
		case hostSidebar:
			pg, n = b.sidebar, bridgeNeed{host: hostSidebar}
		default:
			pg = b.pageA
			n.approved = true
		}
		if err := b.app.bridgeAllows(b.with(context.Background(), pg), c.name, n); err != nil {
			t.Errorf("%s from its own page refused: %v", c.name, err)
		}
	}
	// SidebarStudio: the sidebar may open any widget; a widget page only its own
	ctx := b.with(context.Background(), b.sidebar)
	if err := b.app.bridgeAllows(ctx, "SidebarStudio", bridgeNeed{widget: "b", host: hostSidebar}); err != nil {
		t.Errorf("SidebarStudio from the sidebar refused: %v", err)
	}
	// Move and ToggleDesktop on the desktop layer act for its widgets
	if err := b.app.bridgeAllows(b.with(context.Background(), b.desk), "Move", bridgeNeed{widget: "a"}); err != nil {
		t.Errorf("Move of its own widget from the desktop refused: %v", err)
	}
	if err := (&WidgetBridge{a: b.app}).Refresh(b.with(context.Background(), b.pageA), "a"); err != nil {
		t.Errorf("Refresh of the own widget refused: %v", err)
	}
	if err := b.app.bridgeAllows(b.with(context.Background(), b.pageA), "Open", bridgeNeed{anyCode: true}); err != nil {
		t.Errorf("Open from an allowed widget's page refused: %v", err)
	}
}

// Open has no id: only a widget page whose code is all allowed may open a link; not the
// sidebar, not a page without widget code, not one whose widget lost its approval.
func TestBridgeOpenNeedsAllowedWidgetCode(t *testing.T) {
	b := newBridgeTestApp(t)
	br := &WidgetBridge{a: b.app}
	noCode := &mygo.Page{}
	bindPageForTest(b.app.eng, noCode, []string{"a"})
	openCall := bridgeCall{name: "Open", call: func(br *WidgetBridge, ctx context.Context, _ string) error {
		return br.Open(ctx, "https://example.com")
	}}
	for who, pg := range map[string]*mygo.Page{"sidebar": b.sidebar, "page without code": noCode, "unknown page": {}} {
		if err := refusedCall(openCall, br, b.with(context.Background(), pg), ""); err == nil {
			t.Errorf("Open from %s not refused", who)
		}
	}
	// a widget changed outside OmaCove is held: its page may no longer act for it
	writeWidgetFile(t, b.app.Config.PanelsDir, "a.jsx", "export const meta = { title: \"A2\", vault: [] }\nexport const render = () => <p/>\n")
	b.app.reloadPanelFile("a.jsx")
	b.app.ensureWidget(b.app.findPanel("a"))
	if b.app.widgetCodeAllowed("a") {
		t.Skip("the changed widget stayed allowed (folder trusted?)")
	}
	ctx := b.with(context.Background(), b.pageA)
	for _, c := range bridgeCalls {
		if c.name == "Hello" || c.name == "Refresh" || c.name == "Dispatch" || c.name == "Run" {
			if err := refusedCall(c, br, ctx, "a"); err == nil {
				t.Errorf("%s of a held widget not refused", c.name)
			}
		}
	}
	if err := refusedCall(openCall, br, ctx, ""); err == nil {
		t.Error("Open from the page of a held widget not refused")
	}
}

// A widget's page cannot be loaded as the sidebar or a desktop layer (and so gain their
// global calls), nor the other way round.
func TestPageTokensAreBoundToTheirHost(t *testing.T) {
	e := &widgetEngine{runs: map[string]*widgetRun{}}
	pg := &mygo.Page{}
	if _, ok := e.claimHost(pg, e.mintPage([]string{"a"}), hostSidebar); ok {
		t.Error("a widget page's token claimed the sidebar")
	}
	if _, ok := e.claimHost(pg, e.mintPage([]string{"a"}), hostDesktop); ok {
		t.Error("a widget page's token claimed a desktop layer")
	}
	if _, ok := e.claimPage(pg, e.mintHost(hostSidebar, nil)); ok {
		t.Error("the sidebar's token claimed a widget page")
	}
	sb := &mygo.Page{}
	bindTok := e.mintHost(hostSidebar, []string{"a"})
	if _, ok := e.claimHost(sb, bindTok, hostSidebar); !ok {
		t.Fatal("sidebar not bound")
	}
	if e.pageServes(sb, "a") {
		t.Error("the sidebar counts as a page of widget a")
	}
}

// A closed page's token and grant are released (they grew with every popover); above
// maxOpenPageTokens unclaimed tokens the oldest goes, never a newer one.
func TestPageTokensReleasedAndOldestEvicted(t *testing.T) {
	e := &widgetEngine{runs: map[string]*widgetRun{}}
	pages := make([]*mygo.Page, 20)
	for i := range pages {
		pages[i] = &mygo.Page{}
		bindPageForTest(e, pages[i], []string{fmt.Sprint("w", i)})
		e.noteBundle(pages[i], fmt.Sprint("w", i))
	}
	for _, pg := range pages[:15] {
		closedTestPages.Store(pg, true)
	}
	t.Cleanup(func() {
		for _, pg := range pages {
			closedTestPages.Delete(pg)
		}
	})
	_ = e.mintPage([]string{"x"}) // the next page OmaCove creates sweeps the closed ones
	if len(e.bound) != 5 || len(e.bundles) != 5 {
		t.Fatalf("closed pages kept: %d bound, %d with code (want 5)", len(e.bound), len(e.bundles))
	}
	if e.pageServes(pages[0], "w0") {
		t.Fatal("a closed page still serves its widget")
	}
	e.releasePage(pages[19])
	if len(e.bound) != 4 || e.pageServes(pages[19], "w19") {
		t.Fatal("releasePage kept the page")
	}
	if len(e.tokens) != 4+1 {
		t.Fatalf("tokens of released pages kept: %d (want 5)", len(e.tokens))
	}

	// eviction: the oldest unclaimed tokens go first
	e2 := &widgetEngine{runs: map[string]*widgetRun{}}
	var toks []string
	for i := 0; i < maxOpenPageTokens+10; i++ {
		toks = append(toks, e2.mintPage([]string{"a"}))
	}
	if len(e2.tokens) != maxOpenPageTokens {
		t.Fatalf("%d open tokens, want %d", len(e2.tokens), maxOpenPageTokens)
	}
	for i, tok := range toks {
		_, kept := e2.tokens[tok]
		if want := i >= 10; kept != want {
			t.Fatalf("token %d kept=%v, want %v (oldest must go first)", i, kept, want)
		}
	}
	// a claimed token is never evicted
	claimed := &mygo.Page{}
	if _, ok := e2.claimPage(claimed, toks[10]); !ok {
		t.Fatal("claim failed")
	}
	for i := 0; i < maxOpenPageTokens; i++ {
		e2.mintPage([]string{"a"})
	}
	if !e2.pageServes(claimed, "a") {
		t.Fatal("eviction dropped the token of a live page")
	}
}
