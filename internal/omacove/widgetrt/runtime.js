// OmaCove widget runtime for the web views: mounts Übersicht-style widgets, gets their
// state from OmaCove (which runs their commands), and on the desktop tells OmaCove where
// the widgets are, so that only they take the mouse.
(function () {
  "use strict";
  var R = window.preactCompat;
  window.React = R;
  var cfg = window.__omamacConfig || { mode: "tile" };
  var mode = cfg.mode;
  var widgets = {};
  var order = [];
  var root = document.getElementById("root");

  function call(method) {
    var args = Array.prototype.slice.call(arguments, 1);
    if (!window.mygo || !window.mygo.call) return Promise.reject(new Error("OmaCove bridge missing"));
    return window.mygo.call.apply(window.mygo, ["OmaCove." + method].concat(args));
  }

  window.addEventListener("error", function (e) {
    call("Log", window.__currentWidget || cfg.mode, (e.message || "error") + (e.filename ? " (" + e.filename + ":" + e.lineno + ")" : "")).catch(function () {});
  });
  window.addEventListener("unhandledrejection", function (e) {
    call("Log", cfg.mode, "unhandled: " + String(e.reason && (e.reason.message || e.reason))).catch(function () {});
  });

  window.__omamacHost = {
    run: function (id, cmd) { return call("Run", id, cmd); },
    open: function (url) { call("Open", url); },
    refresh: function (id) { call("Refresh", id); }
  };

  // Links open in the browser, not in the widget.
  document.addEventListener("click", function (e) {
    var a = e.target && e.target.closest ? e.target.closest("a[href]") : null;
    if (!a) return;
    var href = a.getAttribute("href");
    if (/^(https?:|mailto:)/i.test(href)) {
      e.preventDefault();
      call("Open", href);
    }
  }, true);

  function errorBox(title, err) {
    return R.createElement("div", { className: "omamac-error" },
      R.createElement("strong", null, title),
      R.createElement("pre", null, String((err && (err.stack || err.message)) || err)));
  }

  var Boundary = (function () {
    function B(props) { R.Component.call(this, props); this.state = { err: null }; }
    B.prototype = Object.create(R.Component.prototype);
    B.prototype.constructor = B;
    B.getDerivedStateFromError = function (err) { return { err: err }; };
    B.prototype.componentDidCatch = function (err) {
      this.setState({ err: err });
      call("Log", this.props.id, "render: " + String(err && (err.stack || err.message) || err)).catch(function () {});
    };
    B.prototype.componentDidUpdate = function (prev) {
      if (prev.version !== this.props.version && this.state.err) this.setState({ err: null });
    };
    B.prototype.render = function () {
      if (this.state.err) return errorBox("render: " + this.props.id, this.state.err);
      return this.props.children;
    };
    return B;
  })();

  function Body(props) {
    var w = props.w;
    var exp = w.exports || {};
    var state = w.state || exp.initialState || { output: "" };
    if (w.loadError) return errorBox(w.id, w.loadError);
    if (typeof exp.render === "function") {
      return exp.render(state, function (ev) { return call("Dispatch", w.id, ev); });
    }
    return R.createElement("div", { className: "omamac-output" }, String(state.output == null ? "" : state.output));
  }

  function paint(w) {
    w.version = (w.version || 0) + 1;
    R.render(R.createElement(Boundary, { id: w.id, version: w.version }, R.createElement(Body, { w: w })), w.el);
    scheduleLayout();
  }

  function setPos(el, x, y) {
    el.style.setProperty("left", x + "px", "important");
    el.style.setProperty("top", y + "px", "important");
    el.style.setProperty("right", "auto", "important");
    el.style.setProperty("bottom", "auto", "important");
  }

  function mount(w) {
    var el = document.createElement("div");
    el.id = "widget-" + w.id;
    var cls = "";
    try { cls = window.__ubClass(w.exports && w.exports.className); } catch (e) { w.loadError = w.loadError || e; }
    w.positioned = !!(cls && window.__ubPositioned(cls));
    el.className = "ub-widget " + (mode === "desktop" ? "ub-desktop" : "ub-inline") + (cls ? " " + cls : "");
    w.el = el;
    root.appendChild(el);
    var pos = cfg.positions && cfg.positions[w.id];
    if (mode === "desktop" && pos) {
      w.placed = true;
      setPos(el, pos.x, pos.y);
    }
    if (mode === "desktop") enableDrag(w);
    paint(w);
    if (mode === "flyout") flyoutChrome(w);
  }

  // Next to the sidebar: a widget without a card of its own gets one, and a few buttons
  // show as the pointer is over it.
  function flyoutChrome(w) {
    requestAnimationFrame(function () {
      var cs = getComputedStyle(w.el);
      var bg = cs.backgroundColor;
      if (!bg || bg === "transparent" || /rgba\([^)]*,\s*0\)$/.test(bg)) w.el.classList.add("omamac-card");
    });
    var bar = document.createElement("div");
    bar.className = "omamac-tools";
    function btn(text, title, fn) {
      var b = document.createElement("button");
      b.textContent = text;
      b.title = title;
      b.addEventListener("click", function (e) { e.stopPropagation(); fn(b); });
      bar.appendChild(b);
      return b;
    }
    var L = cfg.labels || {};
    btn("↻", L.refresh || "Refresh", function () { call("Refresh", w.id); });
    var desk = btn("❐", L.desktop || "Desktop", function (b) {
      call("ToggleDesktop", w.id).then(function () {
        setTimeout(function () { call("OnDesktop", w.id).then(function (on) { b.classList.toggle("on", !!on); }); }, 150);
      });
    });
    call("OnDesktop", w.id).then(function (on) { desk.classList.toggle("on", !!on); }, function () {});
    btn("⚙", L.studio || "OmaCove", function () { call("SidebarStudio", w.id); });
    document.body.appendChild(bar);
  }

  // Option-drag moves a widget on the desktop; OmaCove remembers where it was put.
  function enableDrag(w) {
    w.el.addEventListener("mousedown", function (e) {
      if (!e.altKey || e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      var r = w.el.getBoundingClientRect();
      var dx = e.clientX - r.left, dy = e.clientY - r.top;
      w.el.classList.add("ub-dragging");
      function move(ev) {
        setPos(w.el, Math.round(ev.clientX - dx), Math.round(ev.clientY - dy));
        scheduleLayout();
      }
      function up(ev) {
        document.removeEventListener("mousemove", move, true);
        document.removeEventListener("mouseup", up, true);
        w.el.classList.remove("ub-dragging");
        w.placed = true;
        var x = Math.round(ev.clientX - dx), y = Math.round(ev.clientY - dy);
        setPos(w.el, x, y);
        call("Move", w.id, x, y);
        scheduleLayout();
      }
      document.addEventListener("mousemove", move, true);
      document.addEventListener("mouseup", up, true);
    }, true);
  }

  // ---- desktop layout: widgets that place themselves nowhere go down the right edge ----
  var layoutPending = false;
  var lastRegions = "";
  function scheduleLayout() {
    if (mode !== "desktop" || layoutPending) return;
    layoutPending = true;
    requestAnimationFrame(function () {
      layoutPending = false;
      layout();
    });
  }
  function layout() {
    var y = 16;
    var rects = [];
    order.forEach(function (id) {
      var w = widgets[id];
      if (!w || !w.el) return;
      if (!w.placed && !w.positioned) {
        w.el.style.setProperty("top", y + "px");
        w.el.style.setProperty("right", "20px");
        y += w.el.offsetHeight + 14;
      }
      var r = w.el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0) {
        rects.push({ x: Math.floor(r.left), y: Math.floor(r.top), width: Math.ceil(r.width), height: Math.ceil(r.height) });
      }
    });
    var key = JSON.stringify(rects);
    if (key !== lastRegions) {
      lastRegions = key;
      call("Regions", rects);
    }
  }
  if (mode === "desktop" && window.ResizeObserver) {
    var ro = new ResizeObserver(scheduleLayout);
    ro.observe(root);
    window.addEventListener("resize", scheduleLayout);
  }

  window.__omamac = {
    register: function (id, factory) {
      var w = widgets[id] || { id: id };
      window.__currentWidget = id;
      try {
        w.exports = factory() || {};
      } catch (e) {
        w.exports = {};
        w.loadError = e;
      }
      window.__currentWidget = null;
      widgets[id] = w;
      order.push(id);
      mount(w);
      call("Hello", id).then(function (st) {
        if (st) window.__omamac.state(id, st);
      }, function () {});
      if (mode === "desktop" && window.ResizeObserver) new ResizeObserver(scheduleLayout).observe(w.el);
    },
    failed: function (id, message) {
      var w = { id: id, exports: {}, loadError: message };
      widgets[id] = w;
      order.push(id);
      mount(w);
    },
    state: function (id, st) {
      var w = widgets[id];
      if (!w) return;
      w.state = st;
      paint(w);
    }
  };
})();
