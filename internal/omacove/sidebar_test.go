package omacove

import "testing"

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
