package omacove

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func TestWidgetFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"msg":"hello"}`))
	}))
	defer srv.Close()

	src := `
export const command = (dispatch) =>
  fetch("` + srv.URL + `")
    .then((r) => r.json())
    .then((d) => dispatch({ type: "GOT", msg: d.msg }))
    .catch((e) => dispatch({ type: "ERR", msg: String(e) }))
export const render = ({ msg }) => msg || ""
`
	c := compileWidget(t.TempDir(), "t.jsx", src)
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	l, err := loadWidgetLogic("t", c.Code, &fakeHost{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	done := make(chan string, 1)
	l.onState = func(st []byte) {
		if strings.Contains(string(st), "hello") {
			select {
			case done <- string(st):
			default:
			}
		}
	}
	if err := l.runFunctionCommand(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for fetch state; got %s", string(l.stateJSON()))
	}
}

func TestWidgetDocumentUsesRelativeScripts(t *testing.T) {
	a := &App{
		Config: DefaultConfig(),
		panels: []*PanelSpec{{ID: "clock", Type: PanelTypeJSX, Source: "export const render = () => null"}},
	}
	doc := a.widgetDocument("tile", []string{"clock"}, nil)
	if strings.Contains(doc, `<script src="`+widgetScheme+`://`) {
		t.Fatalf("widgetDocument must not use absolute custom-scheme script URLs:\n%s", doc)
	}
	if !strings.Contains(doc, `<script src="/rt/runtime.js"></script>`) {
		t.Fatalf("missing relative runtime script URL:\n%s", doc)
	}
	if !strings.Contains(doc, `<script src="/bundle/clock.js?v=`) {
		t.Fatalf("missing relative bundle script URL:\n%s", doc)
	}
}

func TestMobileStarterWidgetsAndCheck(t *testing.T) {
	old := goos
	goos = "android"
	t.Cleanup(func() { goos = old })

	for _, id := range activeStarterWidgets() {
		if id == "system" || id == "battery" {
			t.Fatalf("mobile starter widgets must not include shell widget %q", id)
		}
	}
	if templateWorksOnCurrentPlatform("system") || templateWorksOnCurrentPlatform("battery") {
		t.Fatal("system and battery should be excluded on mobile")
	}
	if !templateWorksOnCurrentPlatform("clock") || !templateWorksOnCurrentPlatform("weather") || !templateWorksOnCurrentPlatform("focus") {
		t.Fatal("clock, weather and focus should be allowed on mobile")
	}
	// checkWidget must refuse shell commands on mobile instead of trying /bin/sh.
	src := `export const command = "echo hi"; export const render = ({ output }) => output`
	chk := checkWidget(t.Context(), t.TempDir(), "sh", src, nil)
	if chk.CommandErr == "" {
		t.Fatal("expected checkWidget to reject shell command on mobile")
	}
}
