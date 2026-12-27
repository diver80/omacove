package main

import (
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n") // a checkout on Windows
}

func TestGermanPageIsCurrent(t *testing.T) {
	want, err := germanPage(read(t, "docs", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if read(t, "docs", "de", "index.html") != want {
		t.Fatal("docs/de/index.html is out of date: go run ./scripts/sitegen")
	}
	de, err := texts(read(t, "docs", "index.html"), "de")
	if err != nil {
		t.Fatal(err)
	}
	visible, _, _ := strings.Cut(want, "const i18n")
	for _, key := range []string{"hero.title", "phone.title", "faq.1.q", "meta.title"} {
		if de[key] == "" || !strings.Contains(visible, html.EscapeString(de[key])) {
			t.Errorf("%s is missing from the German page", key)
		}
	}
	for _, s := range []string{`<html lang="de"`, `href="https://diver80.github.io/omacove/de/"`, `src="../omamac-screenshots/de/16-dashboard.png"`, `href="../icon.png"`} {
		if !strings.Contains(want, s) {
			t.Errorf("the German page lacks %s", s)
		}
	}
}

// Every screenshot and file the pages point to is in docs/.
func TestPageAssetsExist(t *testing.T) {
	page := read(t, "docs", "index.html")
	for _, m := range assetRe.FindAllStringIndex(page, -1) {
		rest := page[m[0]+1:]
		path := rest[:strings.IndexAny(rest, `"'`)]
		for _, p := range []string{path, strings.Replace(path, "omamac-screenshots/", "omamac-screenshots/de/", 1)} {
			if _, err := os.Stat(filepath.Join("..", "..", "docs", p)); err != nil {
				t.Errorf("missing %s", p)
			}
		}
	}
}
