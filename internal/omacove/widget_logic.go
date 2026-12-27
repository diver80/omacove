package omacove

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// widgetLogic runs a widget's code without a page, in OmaCove's own JavaScript engine:
// its state (initialState, updateState), a command given as a function, init, and
// OmaCove's menubar and status. The web views only render the state it keeps, so every
// view of a widget (desktop, dashboard, popover) shows the same.
type widgetLogic struct {
	id string

	mu       sync.Mutex
	vm       *goja.Runtime
	exports  *goja.Object
	state    goja.Value
	changed  bool
	lastJSON string // the state the pages last got
	closed   bool
	timers   map[int64]*time.Timer
	timerID  int64

	host    logicHost
	onState func(state []byte) // after each change, outside the lock
}

// logicHost is what a widget's code reaches outside: commands, URLs, refreshes.
type logicHost interface {
	runWidgetCommand(id, cmd string) (string, error)
	openURL(url string)
	refreshWidget(id string)
}

// offlineHost is a logicHost that allows no network: fetch() is refused. Code that is not
// allowed yet (the AI's check of a widget it wrote) runs with such a host; without any
// host (reading a widget's meta) there is no network either.
type offlineHost interface {
	logicHost
	offline() bool
}

// fetchAllowed reports whether the widget's code may use the network.
func (l *widgetLogic) fetchAllowed() bool {
	if l.host == nil {
		return false
	}
	if oh, ok := l.host.(offlineHost); ok && oh.offline() {
		return false
	}
	return true
}

// widgetMeta is OmaCove's optional `export const meta = {…}` of a widget.
type widgetMeta struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Icon     string `json:"icon"`
	Size     string `json:"size"` // dashboard tile: small, medium, tall, wide
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	// Vault names the vault variables the widget's command and run() calls need. Only these
	// (read from the source text by staticVault, never from this evaluated value)
	// reach it, once the user allowed its code. nil: not declared (the names its code uses
	// are worked out when it is allowed).
	Vault []string `json:"vault"`
}

const logicCallTimeout = 3 * time.Second

const reactStub = `globalThis.React = {
  createElement: function () { return null; }, Fragment: "fragment", Component: function () {},
  PureComponent: function () {}, useState: function (v) { return [typeof v === "function" ? v() : v, function () {}]; },
  useEffect: function () {}, useLayoutEffect: function () {}, useRef: function (v) { return { current: v }; },
  useMemo: function (f) { return f(); }, useCallback: function (f) { return f; }, useReducer: function (r, s) { return [s, function () {}]; },
  memo: function (c) { return c; }, forwardRef: function (c) { return c; },
  createContext: function () { return { Provider: function () {}, Consumer: function () {} }; }, useContext: function () {}
};`

// loadWidgetLogic evaluates a compiled widget. host may be nil (omacove check runs commands itself).
func loadWidgetLogic(id, code string, host logicHost) (*widgetLogic, error) {
	l := &widgetLogic{id: id, vm: goja.New(), host: host, timers: map[int64]*time.Timer{}}
	vm := l.vm
	vm.SetMaxCallStackSize(2000)
	console := vm.NewObject()
	logFn := func(call goja.FunctionCall) goja.Value {
		var parts []string
		for _, a := range call.Arguments {
			parts = append(parts, a.String())
		}
		logf("widget", "%s: %s", id, truncateStr(strings.Join(parts, " "), 300))
		return goja.Undefined()
	}
	for _, n := range []string{"log", "info", "warn", "error", "debug"} {
		_ = console.Set(n, logFn)
	}
	_ = vm.Set("console", console)
	_ = vm.Set("setTimeout", func(call goja.FunctionCall) goja.Value { return l.addTimer(call, false) })
	_ = vm.Set("setInterval", func(call goja.FunctionCall) goja.Value { return l.addTimer(call, true) })
	clear := func(call goja.FunctionCall) goja.Value {
		id := call.Argument(0).ToInteger()
		if t, ok := l.timers[id]; ok {
			t.Stop()
			delete(l.timers, id)
		}
		return goja.Undefined()
	}
	_ = vm.Set("clearTimeout", clear)
	_ = vm.Set("clearInterval", clear)
	_ = vm.Set("fetch", l.fetchAsync)

	host2 := vm.NewObject()
	_ = host2.Set("run", func(wid, cmd string) goja.Value { return l.runAsync(cmd) })
	_ = host2.Set("open", func(url string) {
		if l.host != nil {
			go l.host.openURL(url)
		}
	})
	_ = host2.Set("refresh", func(string) {
		if l.host != nil {
			go l.host.refreshWidget(id)
		}
	})
	_ = vm.Set("__omacoveHost", host2)
	_ = vm.Set("__currentWidget", id)

	err := l.guard(func() error {
		if _, err := vm.RunString(reactStub); err != nil {
			return err
		}
		if _, err := vm.RunScript("ub.js", rtFile("ub.js")); err != nil {
			return err
		}
		if _, err := vm.RunScript(id+WidgetExt, code); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", id, jsError(err))
	}
	exp := vm.Get(widgetGlobalName)
	if exp == nil || goja.IsUndefined(exp) || goja.IsNull(exp) {
		return nil, fmt.Errorf("%s: the file exports nothing", id)
	}
	l.exports = exp.ToObject(vm)
	if init := l.exports.Get("initialState"); init != nil && !goja.IsUndefined(init) {
		l.state = init
	} else {
		l.state = vm.ToValue(map[string]any{"output": ""})
	}
	return l, nil
}

// jsError shortens a goja exception to its message and place.
func jsError(err error) error {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return errors.New(strings.TrimSpace(ex.String()))
	}
	return err
}

// guard runs fn with a time limit, so an endless loop in a widget cannot hang OmaCove.
func (l *widgetLogic) guard(fn func() error) (err error) {
	t := time.AfterFunc(logicCallTimeout, func() { l.vm.Interrupt("timeout: the widget's code ran longer than 3 s") })
	defer func() {
		t.Stop()
		l.vm.ClearInterrupt()
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return fn()
}

// do runs fn under the lock and reports a changed state afterwards.
func (l *widgetLogic) do(fn func() error) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	err := l.guard(fn)
	changed := l.changed
	l.changed = false
	var st []byte
	if changed {
		st = l.stateJSONLocked()
		if string(st) == l.lastJSON {
			changed = false // the same state: the pages need not paint again
		} else {
			l.lastJSON = string(st)
		}
	}
	cb := l.onState
	l.mu.Unlock()
	if changed && cb != nil {
		cb(st)
	}
	return err
}

func (l *widgetLogic) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	for id, t := range l.timers {
		t.Stop()
		delete(l.timers, id)
	}
	l.vm.Interrupt("closed")
}

func (l *widgetLogic) addTimer(call goja.FunctionCall, repeat bool) goja.Value {
	fn, ok := goja.AssertFunction(call.Argument(0))
	if !ok {
		return goja.Undefined()
	}
	ms := call.Argument(1).ToInteger()
	if ms < 10 {
		ms = 10
	}
	if repeat && ms < 250 {
		ms = 250
	}
	l.timerID++
	id := l.timerID
	var fire func()
	fire = func() {
		_ = l.do(func() error {
			if _, ok := l.timers[id]; !ok {
				return nil
			}
			if !repeat {
				delete(l.timers, id)
			} else {
				l.timers[id] = time.AfterFunc(time.Duration(ms)*time.Millisecond, fire)
			}
			_, err := fn(goja.Undefined())
			return err
		})
	}
	l.timers[id] = time.AfterFunc(time.Duration(ms)*time.Millisecond, fire)
	return l.vm.ToValue(id)
}

// runAsync gives the widget's code a promise for a command's output. Called with the lock held.
func (l *widgetLogic) runAsync(cmd string) goja.Value {
	p, resolve, reject := l.vm.NewPromise()
	go func() {
		var out string
		err := errors.New("run is not available here")
		if l.host != nil {
			out, err = l.host.runWidgetCommand(l.id, cmd)
		}
		_ = l.do(func() error {
			if err != nil {
				return reject(l.vm.NewGoError(err))
			}
			return resolve(out)
		})
	}()
	return l.vm.ToValue(p)
}

var widgetHTTPClient = &http.Client{Timeout: 15 * time.Second}

const maxWidgetFetchBytes = 4 << 20

// fetchAsync provides a minimal fetch(url, init) in the goja widget runtime so widgets
// can call HTTP/HTTPS APIs without spawning curl (works on macOS, Linux, Windows and Android).
func (l *widgetLogic) fetchAsync(call goja.FunctionCall) goja.Value {
	p, resolve, reject := l.vm.NewPromise()
	if !l.fetchAllowed() {
		_ = reject(l.vm.NewTypeError("fetch is not available before the widget is allowed in OmaCove"))
		return l.vm.ToValue(p)
	}
	rawURL := strings.TrimSpace(call.Argument(0).String())
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		_ = reject(l.vm.NewTypeError("fetch only supports http:// and https:// URLs"))
		return l.vm.ToValue(p)
	}
	method := http.MethodGet
	var bodyStr string
	headers := map[string]string{}
	if initArg := call.Argument(1); initArg != nil && !goja.IsUndefined(initArg) && !goja.IsNull(initArg) {
		if obj, ok := initArg.(*goja.Object); ok {
			if m := obj.Get("method"); m != nil && !goja.IsUndefined(m) && !goja.IsNull(m) {
				method = strings.ToUpper(strings.TrimSpace(m.String()))
			}
			if b := obj.Get("body"); b != nil && !goja.IsUndefined(b) && !goja.IsNull(b) {
				bodyStr = b.String()
			}
			if h := obj.Get("headers"); h != nil && !goja.IsUndefined(h) && !goja.IsNull(h) {
				if ho, ok := h.(*goja.Object); ok {
					for _, k := range ho.Keys() {
						headers[k] = ho.Get(k).String()
					}
				}
			}
		}
	}
	go func() {
		var bodyReader io.Reader
		if bodyStr != "" {
			bodyReader = strings.NewReader(bodyStr)
		}
		req, err := http.NewRequest(method, rawURL, bodyReader)
		if err == nil {
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			if req.Header.Get("User-Agent") == "" {
				req.Header.Set("User-Agent", "OmaCove")
			}
		}
		var resp *http.Response
		var data []byte
		if err == nil {
			resp, err = widgetHTTPClient.Do(req)
		}
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(resp.Body, maxWidgetFetchBytes))
			_ = resp.Body.Close()
		}
		_ = l.do(func() error {
			if err != nil {
				return reject(l.vm.NewGoError(err))
			}
			text := string(data)
			res := l.vm.NewObject()
			_ = res.Set("ok", resp.StatusCode >= 200 && resp.StatusCode < 300)
			_ = res.Set("status", resp.StatusCode)
			_ = res.Set("statusText", resp.Status)
			_ = res.Set("text", func() goja.Value {
				tp, tres, _ := l.vm.NewPromise()
				_ = tres(text)
				return l.vm.ToValue(tp)
			})
			_ = res.Set("json", func() goja.Value {
				jp, jres, jrej := l.vm.NewPromise()
				var v any
				if jerr := json.Unmarshal(data, &v); jerr != nil {
					_ = jrej(l.vm.NewGoError(jerr))
				} else {
					_ = jres(v)
				}
				return l.vm.ToValue(jp)
			})
			return resolve(res)
		})
	}()
	return l.vm.ToValue(p)
}

// dispatchFunc is the dispatch a widget's code gets: its events go through updateState.
func (l *widgetLogic) dispatchFunc() goja.Value {
	return l.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		l.applyLocked(call.Argument(0))
		return goja.Undefined()
	})
}

// applyLocked runs updateState(event, state). Called with the lock held.
func (l *widgetLogic) applyLocked(ev goja.Value) {
	if fn, ok := goja.AssertFunction(l.exports.Get("updateState")); ok {
		next, err := fn(goja.Undefined(), ev, l.state)
		if err != nil {
			logf("widget", "%s: updateState: %v", l.id, jsError(err))
			return
		}
		l.state = next
	} else {
		obj := l.vm.NewObject()
		if prev, ok := l.state.(*goja.Object); ok && prev != nil {
			for _, k := range prev.Keys() {
				_ = obj.Set(k, prev.Get(k))
			}
		}
		if e, ok := ev.(*goja.Object); ok && e != nil {
			isRun := e.Get("type") != nil && e.Get("type").String() == "UB/COMMAND_RAN"
			for _, k := range e.Keys() {
				if isRun && k == "type" {
					continue
				}
				_ = obj.Set(k, e.Get(k))
			}
		}
		l.state = obj
	}
	l.changed = true
}

// commandRan takes the output of the widget's shell command into its state.
func (l *widgetLogic) commandRan(output string, runErr string) {
	_ = l.do(func() error {
		ev := l.vm.NewObject()
		_ = ev.Set("type", "UB/COMMAND_RAN")
		_ = ev.Set("output", output)
		if runErr != "" {
			_ = ev.Set("error", runErr)
		} else {
			_ = ev.Set("error", goja.Null())
		}
		l.applyLocked(ev)
		return nil
	})
}

// dispatch takes an event a view dispatched (JSON).
func (l *widgetLogic) dispatch(raw []byte) error {
	return l.do(func() error {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		l.applyLocked(l.vm.ToValue(v))
		return nil
	})
}

func (l *widgetLogic) stateJSONLocked() []byte {
	if l.state == nil {
		return []byte("null")
	}
	b, err := json.Marshal(l.state.Export())
	if err != nil {
		return []byte(`{"output":"","error":"state is not JSON"}`)
	}
	return b
}

func (l *widgetLogic) stateJSON() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stateJSONLocked()
}

// textExport reads an export that is a string or a function of the state.
func (l *widgetLogic) textExport(name string) string {
	var s string
	_ = l.do(func() error {
		v := l.exports.Get(name)
		if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
			return nil
		}
		if fn, ok := goja.AssertFunction(v); ok {
			r, err := fn(goja.Undefined(), l.state)
			if err != nil {
				logf("widget", "%s: %s: %v", l.id, name, jsError(err))
				return nil
			}
			v = r
		}
		if v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
			s = strings.TrimSpace(v.String())
		}
		return nil
	})
	return s
}

func (l *widgetLogic) menubar() string { return l.textExport("menubar") }

func (l *widgetLogic) status() string {
	s := strings.ToLower(l.textExport("status"))
	switch s {
	case "ok", "warn", "crit", "info":
		return s
	}
	return ""
}

func (l *widgetLogic) meta() widgetMeta {
	var m widgetMeta
	_ = l.do(func() error {
		v := l.exports.Get("meta")
		if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
			return nil
		}
		b, err := json.Marshal(v.Export())
		if err == nil {
			_ = json.Unmarshal(b, &m)
		}
		return nil
	})
	return m
}

// commandInfo tells what the widget runs: a shell command, a function, or nothing, and
// how often (0: only when asked). Übersicht's default is every second.
func (l *widgetLogic) commandInfo() (shell string, isFunc bool, every time.Duration) {
	_ = l.do(func() error {
		v := l.exports.Get("command")
		if v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
			if _, ok := goja.AssertFunction(v); ok {
				isFunc = true
			} else {
				shell = strings.TrimSpace(v.String())
			}
		}
		every = time.Second
		if f := l.exports.Get("refreshFrequency"); f != nil && !goja.IsUndefined(f) {
			if b, ok := f.Export().(bool); ok && !b {
				every = 0
			} else if ms := f.ToFloat(); ms > 0 {
				every = time.Duration(ms) * time.Millisecond
			}
		}
		return nil
	})
	return
}

// runFunctionCommand calls a command given as function(dispatch).
func (l *widgetLogic) runFunctionCommand() error {
	return l.do(func() error {
		fn, ok := goja.AssertFunction(l.exports.Get("command"))
		if !ok {
			return nil
		}
		_, err := fn(goja.Undefined(), l.dispatchFunc())
		if err != nil {
			return jsError(err)
		}
		return nil
	})
}

// runInit calls init(dispatch) once, when the widget starts.
func (l *widgetLogic) runInit() error {
	return l.do(func() error {
		fn, ok := goja.AssertFunction(l.exports.Get("init"))
		if !ok {
			return nil
		}
		_, err := fn(goja.Undefined(), l.dispatchFunc())
		if err != nil {
			return jsError(err)
		}
		return nil
	})
}

// renderCheck calls render(state, dispatch) once, without a browser: errors in the
// widget's top-level render (a missing field, a typo) show up before it is on the desktop.
func (l *widgetLogic) renderCheck() error {
	return l.do(func() error {
		fn, ok := goja.AssertFunction(l.exports.Get("render"))
		if !ok {
			return nil
		}
		if _, err := fn(goja.Undefined(), l.state, l.dispatchFunc()); err != nil {
			return fmt.Errorf("render: %w", jsError(err))
		}
		return nil
	})
}
