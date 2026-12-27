package omacove

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// bindPageForTest binds pg to ids the way OmaCove does when it creates a page.
func bindPageForTest(e *widgetEngine, pg *mygo.Page, ids []string) {
	if _, ok := e.claimPage(pg, e.mintPage(ids)); !ok {
		panic("bind failed")
	}
}

type testPageKey struct{}

// asPage makes requests and bridge calls with ctx look as if page pg made them.
func asPage(t *testing.T) func(ctx context.Context, pg *mygo.Page) context.Context {
	t.Helper()
	old := callerPage
	callerPage = func(ctx context.Context) *mygo.Page {
		pg, _ := ctx.Value(testPageKey{}).(*mygo.Page)
		return pg
	}
	t.Cleanup(func() { callerPage = old })
	return func(ctx context.Context, pg *mygo.Page) context.Context {
		return context.WithValue(ctx, testPageKey{}, pg)
	}
}

func serveAs(app *App, with func(context.Context, *mygo.Page) context.Context, pg *mygo.Page, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", target, nil)
	r = r.WithContext(with(r.Context(), pg))
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); app.serveWidgets(w, r) }()
	select {
	case <-done:
		return w
	case <-time.After(5 * time.Second):
		// not refused: it went on to build the document on the main thread, which tests lack
		return &httptest.ResponseRecorder{Code: http.StatusOK, Body: new(bytes.Buffer)}
	}
}

// Re-review of PR #15, finding A: approved widget A must not become widget B by loading
// B's page and code from its own page – which widgets a page is for is fixed when OmaCove
// creates it, not by what the page requests later.
func TestPageCannotLoadAnotherWidgetToBorrowItsGrant(t *testing.T) {
	app := newTestApp(t)
	_ = app.Vault.Set("GH", "gh-secret-value-789", "")
	dir := app.Config.PanelsDir
	writeWidgetFile(t, dir, "a.jsx", "export const meta = { title: \"A\", vault: [] }\nexport const render = () => <div/>\n")
	writeWidgetFile(t, dir, "b.jsx", "export const meta = { title: \"B\", vault: [\"GH\"] }\nexport const render = () => <div/>\n")
	app.reloadPanelFile("a.jsx")
	app.reloadPanelFile("b.jsx")
	for _, id := range []string{"a", "b"} {
		p := app.findPanel(id)
		app.allowPanel(p)
		app.ensureWidget(p)
	}
	with := asPage(t)
	cmd := "echo \"[$GH]\""

	// A's page, created by OmaCove with A's URL; B's page with B's
	pageA, pageB := &mygo.Page{}, &mygo.Page{}
	urlA := app.widgetURL("a", "tile", "1")
	urlB := app.widgetURL("b", "tile", "1")
	if _, ok := app.eng.claimPage(pageA, tokenOf(t, urlA)); !ok {
		t.Fatal("A's page could not claim its own URL")
	}
	app.eng.noteBundle(pageA, "a")
	if _, ok := app.eng.claimPage(pageB, tokenOf(t, urlB)); !ok {
		t.Fatal("B's page could not claim its own URL")
	}
	app.eng.noteBundle(pageB, "b")

	// A's code: fetch("omacove://w/widget/b"), with no token, A's token, B's (owned) token
	for _, target := range []string{
		"omacove://w/widget/b?mode=tile",
		"omacove://w/widget/b?mode=tile&t=" + tokenOf(t, urlA),
		"omacove://w/widget/b?mode=tile&t=" + tokenOf(t, urlB),
		"omacove://w/widget/b?mode=tile&t=deadbeef",
		"omacove://w/desktop/0?t=" + tokenOf(t, urlB),
	} {
		if w := serveAs(app, with, pageA, target); w.Code != http.StatusForbidden {
			t.Errorf("A's page got %s: %d", target, w.Code)
		}
	}
	if w := serveAs(app, with, pageA, "omacove://w/bundle/b.js"); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "register(") {
		t.Errorf("A's page got B's code: %d", w.Code)
	}
	app.eng.noteBundle(pageA, "b") // even if it were noted, it does not count
	if out, err := app.runFromPage(pageA, "b", cmd); err == nil || strings.Contains(out, "gh-secret-value-789") {
		t.Fatalf("A's page ran as B with B's grant: %q %v", out, err)
	}
	if out, err := app.runFromPage(pageA, "a", cmd); err != nil || strings.Contains(out, "gh-secret-value-789") {
		t.Fatalf("A on its own page: %q %v", out, err)
	}
	// state and events of B are not for A's page either
	b := &WidgetBridge{a: app}
	if _, err := b.Hello(with(context.Background(), pageA), "b"); err == nil {
		t.Error("A's page registered for B's state")
	}
	if err := b.Dispatch(with(context.Background(), pageA), "b", []byte(`{}`)); err == nil {
		t.Error("A's page dispatched to B")
	}
	// an unknown caller is refused (fail closed)
	if _, err := b.Run(with(context.Background(), nil), "b", cmd); err == nil {
		t.Error("an unknown caller page ran as B")
	}
	// B on its own page keeps its grant
	if out, err := app.runFromPage(pageB, "b", cmd); err != nil || !strings.Contains(out, "[gh-secret-value-789]") {
		t.Fatalf("B on its own page lost its grant: %q %v", out, err)
	}
	// B's token stays B's page's: a reload works, another page cannot take it over
	if _, ok := app.eng.claimPage(pageB, tokenOf(t, urlB)); !ok {
		t.Error("B's page could not reload")
	}
	if _, ok := app.eng.claimPage(&mygo.Page{}, tokenOf(t, urlB)); ok {
		t.Error("another page took over B's token")
	}
}

func tokenOf(t *testing.T, u string) string {
	t.Helper()
	i := strings.Index(u, "&t=")
	if i < 0 {
		t.Fatalf("no token in %s", u)
	}
	return u[i+3:]
}

// Re-review of PR #15, finding B: the files/ route serves only files really inside the
// widget folder – no link out of it, nothing hidden, no vault or approvals file.
func TestFilesRouteRefusesSymlinksOutOfTheFolder(t *testing.T) {
	app := newTestApp(t)
	dir := app.Config.PanelsDir
	if err := os.MkdirAll(filepath.Join(dir, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	secret := filepath.Join(outside, "id_ed25519")
	_ = os.WriteFile(secret, []byte("ssh-SECRET-KEY"), 0o600)
	_ = os.MkdirAll(filepath.Join(outside, "d"), 0o755)
	_ = os.WriteFile(filepath.Join(outside, "d", "x.json"), []byte("dir-SECRET"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "img", "logo.svg"), []byte("<svg/>"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "vault.json"), []byte("vault-SECRET"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".hidden"), []byte("hidden-SECRET"), 0o600)
	if err := os.Symlink(secret, filepath.Join(dir, "settings.json")); err != nil {
		t.Skip("no symlinks:", err)
	}
	_ = os.Symlink(filepath.Join(outside, "d"), filepath.Join(dir, "linkdir"))
	_ = os.Symlink(filepath.Join(dir, "img", "logo.svg"), filepath.Join(dir, "logo.svg"))
	_ = os.Symlink(filepath.Join(dir, ".hidden"), filepath.Join(dir, "visible.txt"))
	_ = os.Symlink(filepath.Join(dir, "vault.json"), filepath.Join(dir, "v.txt"))
	with := asPage(t)
	pg := &mygo.Page{}

	for _, f := range []string{"settings.json", "linkdir/x.json", "vault.json", ".hidden", "visible.txt", "v.txt", "../config.json", "img/../../config.json"} {
		w := serveAs(app, with, pg, "omacove://w/files/"+f)
		if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "SECRET") {
			t.Errorf("files/%s served: %d %q", f, w.Code, w.Body.String())
		}
	}
	for _, f := range []string{"img/logo.svg", "logo.svg"} {
		w := serveAs(app, with, pg, "omacove://w/files/"+f)
		if w.Code != http.StatusOK || w.Body.String() != "<svg/>" {
			t.Errorf("files/%s inside the folder not served: %d %q", f, w.Code, w.Body.String())
		}
	}
}
