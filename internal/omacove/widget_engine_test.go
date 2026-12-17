package omacove

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const testWidget = `import { css, run } from "uebersicht"

export const command = "echo 42"
export const refreshFrequency = 5000
export const meta = { title: "CPU", icon: "🧠", size: "small" }
export const menubar = ({ output }) => "🧠 " + output.trim() + "%"
export const status = ({ output }) => Number(output) > 90 ? "crit" : "ok"
export const className = css` + "`" + `
  top: 20px; left: 30px;
  color: var(--fg);
  &:hover { color: red; }
  .big { font-size: 20px; }
` + "`" + `
export const render = ({ output }) => <div className="big">{output}</div>
`

type fakeHost struct{ ran []string }

func (h *fakeHost) runWidgetCommand(id, cmd string) (string, error) {
	h.ran = append(h.ran, cmd)
	return "out:" + cmd, nil
}
func (h *fakeHost) openURL(string)       {}
func (h *fakeHost) refreshWidget(string) {}

func TestWidgetCompileAndLogic(t *testing.T) {
	c := compileWidget(t.TempDir(), "cpu.jsx", testWidget)
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	l, err := loadWidgetLogic("cpu", c.Code, &fakeHost{})
	if err != nil {
		t.Fatal(err)
	}
	shell, isFunc, every := l.commandInfo()
	if shell != "echo 42" || isFunc || every != 5*time.Second {
		t.Fatalf("command info: %q %v %v", shell, isFunc, every)
	}
	if m := l.meta(); m.Title != "CPU" || m.Icon != "🧠" || m.Size != "small" {
		t.Fatalf("meta: %+v", m)
	}
	var got []byte
	l.onState = func(b []byte) { got = b }
	l.commandRan("42\n", "")
	if !strings.Contains(string(got), `"output":"42\n"`) {
		t.Fatalf("state: %s", got)
	}
	if mb := l.menubar(); mb != "🧠 42%" {
		t.Fatalf("menubar: %q", mb)
	}
	if st := l.status(); st != "ok" {
		t.Fatalf("status: %q", st)
	}
}

func TestWidgetFunctionCommandAndRun(t *testing.T) {
	src := `import { run } from "uebersicht"
export const command = (dispatch) => run("date").then(out => dispatch({ type: "DATE", out }))
export const initialState = { out: "" }
export const updateState = (ev, prev) => ev.type === "DATE" ? { ...prev, out: ev.out } : prev
export const render = ({ out }) => <b>{out}</b>
`
	c := compileWidget(t.TempDir(), "d.jsx", src)
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	h := &fakeHost{}
	l, err := loadWidgetLogic("d", c.Code, h)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []byte, 4)
	l.onState = func(b []byte) { done <- b }
	if err := l.runFunctionCommand(); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-done:
		var st map[string]any
		_ = json.Unmarshal(b, &st)
		if st["out"] != "out:date" {
			t.Fatalf("state: %s", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no state after run")
	}
}

func TestWidgetCompileError(t *testing.T) {
	c := compileWidget(t.TempDir(), "bad.jsx", "export const render = () => <div>")
	if c.Err == nil || !strings.Contains(c.Err.Error(), "bad.jsx:1") {
		t.Fatalf("want a compile error with its place, got %v", c.Err)
	}
}

func TestWidgetEndlessLoopStops(t *testing.T) {
	c := compileWidget(t.TempDir(), "loop.jsx", "while (true) {}\nexport const render = () => null")
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	start := time.Now()
	if _, err := loadWidgetLogic("loop", c.Code, nil); err == nil {
		t.Fatal("an endless loop should fail")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("took too long")
	}
}
