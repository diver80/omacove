package omacove

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestInSidebar(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		p    PanelSpec
		want bool
	}{
		{PanelSpec{Type: PanelTypeJSX}, true},
		{PanelSpec{Type: PanelTypeJSX, Sidebar: &no}, false},
		{PanelSpec{Type: PanelTypeNative, BuiltinKind: BuiltinJiraWeek, DashboardOff: true}, false},
		{PanelSpec{Type: PanelTypeNative, BuiltinKind: BuiltinJiraWeek}, true},
		{PanelSpec{Type: PanelTypeNative, BuiltinKind: BuiltinJiraWeek, DashboardOff: true, Enabled: true}, true},
		{PanelSpec{Type: PanelTypeNative, BuiltinKind: BuiltinJiraWeek, DashboardOff: true, Sidebar: &yes}, true},
	}
	for i, c := range cases {
		if got := inSidebar(&c.p); got != c.want {
			t.Errorf("case %d: inSidebar = %v, want %v", i, got, c.want)
		}
	}
}

func TestSidebarItemBadge(t *testing.T) {
	cases := []struct{ icon, badge, short, full string }{
		{"⚡", "⚡ 12% · 50%", "12%", "12% · 50%"},
		{"⛅", "☁️ 8°", "8°", "8°"},
		{"🎫", "3 Tickets (1 Prog)", "3 Tickets (1 Prog)", "3 Tickets (1 Prog)"},
		{"🌡", "-3°", "-3°", "-3°"},
		{"🕐", "", "", ""},
	}
	for _, c := range cases {
		it := sidebarItemOf(&PanelSpec{ID: "x", Title: "X", Icon: c.icon, BadgeText: c.badge})
		if it.Badge != c.short || it.Full != c.full {
			t.Errorf("%q: badge %q full %q, want %q %q", c.badge, it.Badge, it.Full, c.short, c.full)
		}
	}
	if it := sidebarItemOf(&PanelSpec{ID: "x", Title: "docker"}); it.Icon != "D" {
		t.Errorf("icon without one = %q, want D", it.Icon)
	}
}

func TestSnapToGrid(t *testing.T) {
	cases := [][3]int{
		{0, 16, 0},
		{7, 16, 0},
		{8, 16, 16},
		{23, 16, 16},
		{24, 16, 32},
		{-7, 16, 0},
		{-8, 16, -16},
		{13, 1, 13},
	}
	for _, c := range cases {
		if got := snapToGrid(c[0], c[1]); got != c[2] {
			t.Errorf("snapToGrid(%d, %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
}

func TestNoteWidgetPageEval(t *testing.T) {
	pg := new(mygo.Page)
	a := &App{eng: &widgetEngine{runs: map[string]*widgetRun{
		"w": {id: "w", pages: map[*mygo.Page]int{pg: 0}},
	}}}
	for i := 1; i < maxPageEvalFails; i++ {
		a.noteWidgetPageEval("w", pg, false)
		if !a.widgetHasPages("w") {
			t.Fatalf("page dropped too early after %d failure(s)", i)
		}
	}
	// A single success resets the consecutive failure counter.
	a.noteWidgetPageEval("w", pg, true)
	for i := 1; i < maxPageEvalFails; i++ {
		a.noteWidgetPageEval("w", pg, false)
	}
	if !a.widgetHasPages("w") {
		t.Fatal("page dropped after reset")
	}
	a.noteWidgetPageEval("w", pg, false)
	if a.widgetHasPages("w") {
		t.Fatal("page should be dropped after maxPageEvalFails consecutive failures")
	}
}

func TestRefreshDesktopLayerKey(t *testing.T) {
	p := &PanelSpec{ID: "clock", Type: PanelTypeJSX, PinnedFloating: true, Source: "export const render = () => null"}
	a := &App{
		Config: DefaultConfig(),
		panels: []*PanelSpec{p},
		layers: map[int]*desktopLayer{0: {display: 0, key: "stale"}},
	}
	p.DesktopPos = &widgetPos{X: 32, Y: 48}
	a.refreshDesktopLayerKey(p)
	ids, pos := a.desktopWidgets(0)
	want := a.layerKey(ids, pos)
	if a.layers[0].key != want {
		t.Errorf("layer key = %q, want %q", a.layers[0].key, want)
	}
}
