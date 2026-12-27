// OmaCove widget library: the "uebersicht" module (run, css, styled, keyframes,
// injectGlobal) and OmaCove's additions (Panel, panelState, HTMLFrame, open, refresh).
// It runs in the widget web views and in OmaCove's own JavaScript engine, where there
// is no DOM: styles are then only remembered, not inserted.
(function (g) {
  "use strict";
  var hasDOM = typeof document !== "undefined";
  var registry = {}; // class name -> CSS text
  var inserted = {};
  var styleEl = null;

  function hash(s) {
    var h = 5381;
    for (var i = 0; i < s.length; i++) h = ((h << 5) + h + s.charCodeAt(i)) | 0;
    return (h >>> 0).toString(36);
  }
  function kebab(k) {
    if (k.indexOf("--") === 0) return k;
    return k.replace(/[A-Z]/g, function (m) { return "-" + m.toLowerCase(); }).replace(/^ms-/, "-ms-");
  }
  var unitless = {
    opacity: 1, zIndex: 1, fontWeight: 1, lineHeight: 1, flex: 1, flexGrow: 1, flexShrink: 1,
    order: 1, zoom: 1, columnCount: 1, gridRow: 1, gridColumn: 1, animationIterationCount: 1,
    fillOpacity: 1, strokeOpacity: 1, scale: 1
  };
  function cssValue(k, v) {
    return typeof v === "number" && v !== 0 && !unitless[k] ? v + "px" : String(v);
  }

  // objText turns an object style (Emotion's object syntax) into nested CSS text.
  function objText(obj) {
    var out = "";
    for (var k in obj) {
      if (!Object.prototype.hasOwnProperty.call(obj, k)) continue;
      var v = obj[k];
      if (v === null || v === undefined || v === false) continue;
      if (Array.isArray(v)) {
        for (var i = 0; i < v.length; i++) out += kebab(k) + ":" + cssValue(k, v[i]) + ";";
      } else if (typeof v === "object") {
        out += k + "{" + objText(v) + "}";
      } else {
        out += kebab(k) + ":" + cssValue(k, v) + ";";
      }
    }
    return out;
  }

  function toText(v, props) {
    if (v === null || v === undefined || v === false || v === true) return "";
    if (typeof v === "function") return toText(v(props || {}), props);
    if (Array.isArray(v)) return v.map(function (x) { return toText(x, props); }).join("");
    if (typeof v === "object") return objText(v);
    var s = String(v);
    if (registry[s] !== undefined) return registry[s]; // a class of css(): compose it
    return s;
  }

  // serialize reads css`…` (a tagged template) or css(obj, "text", …).
  function serialize(args, props) {
    var first = args[0];
    if (first && Array.isArray(first) && first.raw) {
      var s = "";
      for (var i = 0; i < first.length; i++) {
        s += first[i];
        if (i + 1 < args.length) s += toText(args[i + 1], props);
      }
      return s;
    }
    var out = "";
    for (var j = 0; j < args.length; j++) out += toText(args[j], props);
    return out;
  }

  // splitTop splits s at sep outside of parentheses, brackets and quotes.
  function splitTop(s, sep) {
    var parts = [], buf = "", depth = 0, quote = "";
    for (var i = 0; i < s.length; i++) {
      var ch = s[i];
      if (quote) {
        buf += ch;
        if (ch === "\\" && i + 1 < s.length) { buf += s[++i]; continue; }
        if (ch === quote) quote = "";
        continue;
      }
      if (ch === '"' || ch === "'") { quote = ch; buf += ch; continue; }
      if (ch === "(" || ch === "[") depth++;
      if (ch === ")" || ch === "]") depth--;
      if (ch === sep && depth === 0) { parts.push(buf); buf = ""; continue; }
      buf += ch;
    }
    parts.push(buf);
    return parts;
  }

  function scope(sel, head) {
    return splitTop(head, ",").map(function (part) {
      part = part.trim();
      if (part.indexOf("&") >= 0) return part.replace(/&/g, sel);
      return sel + " " + part;
    }).join(",");
  }

  // rules turns nested CSS text into flat rules for the selector sel.
  function rules(sel, text, out) {
    text = text.replace(/\/\*[\s\S]*?\*\//g, "");
    var decls = "", nested = [], buf = "", depth = 0, quote = "";
    for (var i = 0; i < text.length; i++) {
      var ch = text[i];
      if (quote) {
        buf += ch;
        if (ch === "\\" && i + 1 < text.length) { buf += text[++i]; continue; }
        if (ch === quote) quote = "";
        continue;
      }
      if (ch === '"' || ch === "'") { quote = ch; buf += ch; continue; }
      if (ch === "(") depth++;
      if (ch === ")") depth--;
      if (ch === "{" && depth === 0) {
        var level = 1, j = i + 1, q = "";
        while (j < text.length && level > 0) {
          var c = text[j];
          if (q) { if (c === "\\") j++; else if (c === q) q = ""; }
          else if (c === '"' || c === "'") q = c;
          else if (c === "{") level++;
          else if (c === "}") level--;
          j++;
        }
        nested.push([buf.trim(), text.slice(i + 1, j - 1)]);
        buf = "";
        i = j - 1;
        continue;
      }
      if (ch === ";" && depth === 0) {
        if (buf.trim()) decls += buf.trim() + ";";
        buf = "";
        continue;
      }
      buf += ch;
    }
    if (buf.trim() && buf.indexOf(":") > 0) decls += buf.trim() + ";";
    if (decls) out.push(sel + "{" + decls + "}");
    for (var n = 0; n < nested.length; n++) {
      var head = nested[n][0], body = nested[n][1];
      if (/^@(keyframes|-webkit-keyframes|font-face|import|charset)/.test(head)) {
        out.push(head + "{" + body + "}");
      } else if (head.charAt(0) === "@") {
        var inner = [];
        rules(sel, body, inner);
        out.push(head + "{" + inner.join("") + "}");
      } else {
        rules(scope(sel, head), body, out);
      }
    }
    return out;
  }

  function insert(cssText) {
    if (!hasDOM) return;
    if (!styleEl) {
      styleEl = document.createElement("style");
      styleEl.id = "ub-styles";
      (document.head || document.documentElement).appendChild(styleEl);
    }
    styleEl.appendChild(document.createTextNode(cssText + "\n"));
  }

  function classFor(text) {
    var name = "ub-" + hash(text);
    if (registry[name] === undefined) registry[name] = text;
    if (!inserted[name]) {
      inserted[name] = true;
      insert(rules("." + name, text, []).join("\n"));
    }
    return name;
  }

  function css() { return classFor(serialize(arguments)); }

  // positioned reports whether a class of css() places itself (top, left, right, bottom).
  function positioned(name) {
    var text = registry[name];
    if (!text) return false;
    var flat = text.replace(/\{[^{}]*\}/g, "");
    return /(^|[;\s{])(top|left|right|bottom|inset)\s*:/.test(flat);
  }

  function keyframes() {
    var text = serialize(arguments);
    var name = "ub-kf-" + hash(text);
    if (!inserted[name]) {
      inserted[name] = true;
      insert("@keyframes " + name + "{" + text + "}");
    }
    return name;
  }

  function injectGlobal() {
    var text = serialize(arguments);
    var key = "g-" + hash(text);
    if (!inserted[key]) {
      inserted[key] = true;
      var out = [];
      // top-level rules keep their own selectors
      var tmp = rules("__G__", text, out).map(function (r) { return r.replace(/__G__ ?/g, ""); });
      insert(tmp.join("\n"));
    }
  }

  var tags = ("a abbr article aside b blockquote button canvas caption code col dd details div dl dt em " +
    "fieldset figcaption figure footer form h1 h2 h3 h4 h5 h6 header hr i iframe img input label legend li " +
    "main mark nav ol option p pre progress section select small span strong sub summary sup table tbody td " +
    "textarea tfoot th thead time tr u ul video svg path circle rect line polyline polygon g text ellipse").split(" ");

  function makeStyled(React) {
    function styled(tag) {
      return function () {
        var args = arguments;
        var Comp = function (props) {
          var name = classFor(serialize(args, props));
          var p = {};
          for (var k in props) if (k !== "children" && k !== "as" && k !== "theme") p[k] = props[k];
          p.className = props.className ? props.className + " " + name : name;
          return React.createElement(props.as || tag, p, props.children);
        };
        Comp.displayName = "Styled(" + (typeof tag === "string" ? tag : tag.displayName || tag.name || "Component") + ")";
        return Comp;
      };
    }
    tags.forEach(function (t) { styled[t] = styled(t); });
    return styled;
  }

  // ---- OmaCove's panel helpers (widgets migrated from the earlier panel format) ----

  // panelState merges a command's output into a panel: its JSON object, or KEY=VALUE lines.
  function panelState(base, output) {
    var p = {};
    for (var k in base) p[k] = base[k];
    var raw = String(output || "").trim();
    if (!raw) return p;
    if (raw.charAt(0) === "{") {
      try {
        var d = JSON.parse(raw);
        if (d.badge_text) p.badge_text = d.badge_text;
        if (d.status) p.status = d.status;
        if (d.subtitle) p.subtitle = d.subtitle;
        if (d.metrics && d.metrics.length) p.metrics = d.metrics;
        if (d.rows && d.rows.length) p.rows = d.rows;
        if (d.actions && d.actions.length) p.actions = d.actions;
        return p;
      } catch (e) { /* lines below */ }
    }
    var rows = [];
    raw.split("\n").forEach(function (line) {
      line = line.trim();
      if (!line) return;
      if (line.indexOf("BADGE=") === 0) { p.badge_text = line.slice(6); return; }
      if (line.indexOf("STATUS=") === 0) { p.status = line.slice(7).toLowerCase(); return; }
      var eq = line.indexOf("=");
      if (eq > 0 && eq < 40) rows.push({ left: line.slice(0, eq).trim(), right: line.slice(eq + 1).trim(), status: "info" });
    });
    if (rows.length && !(p.rows && p.rows.length)) p.rows = rows;
    return p;
  }

  var statusColor = { ok: "var(--green)", warn: "var(--yellow)", crit: "var(--red)", info: "var(--blue)" };

  function makePanel(React, ub) {
    var h = React.createElement;
    var panelCss = null;
    function cls() {
      if (panelCss) return panelCss;
      panelCss = css({
        display: "flex", flexDirection: "column", gap: 10, minWidth: 260,
        "& .sub": { color: "var(--muted)", fontSize: 12 },
        "& .metrics": { display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(130px, 1fr))", gap: 8 },
        "& .metric": { background: "var(--surface)", borderRadius: 10, padding: "8px 10px" },
        "& .metric .label": { fontSize: 11, color: "var(--muted)", display: "flex", justifyContent: "space-between", gap: 6 },
        "& .metric .value": { fontSize: 20, fontWeight: 700, marginTop: 2 },
        "& .bar": { height: 4, borderRadius: 2, background: "var(--border)", marginTop: 6, overflow: "hidden" },
        "& .bar > div": { height: "100%", borderRadius: 2 },
        "& .rows": { background: "var(--surface)", borderRadius: 10, padding: "4px 10px" },
        "& .row": { display: "flex", alignItems: "center", gap: 8, padding: "5px 0", fontSize: 12, borderBottom: "1px solid var(--border)" },
        "& .row:last-child": { borderBottom: "none" },
        "& .row .left": { flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" },
        "& .row .right": { color: "var(--muted)" },
        "& .row a": { color: "var(--accent)", textDecoration: "none" },
        "& .badge": { fontSize: 10, fontWeight: 700, padding: "2px 6px", borderRadius: 99, background: "var(--border)" },
        "& .actions": { display: "flex", flexWrap: "wrap", gap: 6 },
        "& button": { font: "inherit", fontSize: 12, padding: "5px 10px", borderRadius: 8, border: "1px solid var(--border)", background: "var(--surface)", color: "var(--fg)", cursor: "pointer" },
        "& button.primary": { background: "var(--accent)", color: "var(--bg)", borderColor: "var(--accent)" },
        "& button.danger": { background: "var(--red)", color: "var(--bg)", borderColor: "var(--red)" }
      });
      return panelCss;
    }
    function act(a) {
      if (a.url) ub.open(a.url);
      else if (a.command) ub.run(a.command).then(function () { ub.refresh(); }, function () {});
    }
    return function Panel(p) {
      var metrics = p.metrics || [], rows = p.rows || [], actions = p.actions || [];
      return h("div", { className: cls() },
        p.subtitle ? h("div", { className: "sub" }, p.subtitle) : null,
        metrics.length ? h("div", { className: "metrics" }, metrics.map(function (m, i) {
          var color = statusColor[m.status] || "var(--accent)";
          return h("div", { className: "metric", key: i },
            h("div", { className: "label" }, h("span", null, m.label), m.unit ? h("span", null, m.unit) : null),
            h("div", { className: "value", style: { color: color } }, m.value),
            m.progress ? h("div", { className: "bar" }, h("div", { style: { width: Math.max(0, Math.min(100, m.progress)) + "%", background: color } })) : null);
        })) : null,
        rows.length ? h("div", { className: "rows" }, rows.map(function (r, i) {
          var color = statusColor[r.status] || "var(--muted)";
          return h("div", { className: "row", key: i },
            h("span", { className: "left", title: r.left }, r.left),
            r.url ? h("a", { href: r.url }, r.right || "↗") : h("span", { className: "right" }, r.right),
            r.badge ? h("span", { className: "badge", style: { color: color } }, r.badge) : null);
        })) : null,
        actions.length ? h("div", { className: "actions" }, actions.map(function (a, i) {
          return h("button", { key: i, className: a.style || "", onClick: function () { act(a); } }, a.label);
        })) : null);
    };
  }

  function makeHTMLFrame(React) {
    var h = React.createElement;
    return function HTMLFrame(props) {
      var ref = React.useRef ? React.useRef(null) : { current: null };
      function push() {
        var f = ref.current;
        try { if (f && f.contentWindow && f.contentWindow.onOmaCoveUpdate) f.contentWindow.onOmaCoveUpdate(props.data || {}); } catch (e) { /* not ready */ }
      }
      if (React.useEffect) React.useEffect(push);
      return h("iframe", {
        ref: ref, srcDoc: props.html, onLoad: push,
        style: { border: 0, width: props.width || "100%", height: props.height || 340, background: "transparent", display: "block" }
      });
    };
  }

  // __ubFor gives a widget its own module: run, dispatch and refresh go to that widget.
  g.__ubFor = function (id) {
    var React = g.React;
    var host = g.__omacoveHost || {};
    var ub = {
      css: css,
      keyframes: keyframes,
      injectGlobal: injectGlobal,
      React: React,
      run: function (cmd) { return host.run ? host.run(id, String(cmd)) : Promise.reject(new Error("run is not available")); },
      open: function (url) { if (host.open) host.open(String(url)); },
      refresh: function () { if (host.refresh) host.refresh(id); },
      panelState: panelState
    };
    ub.styled = makeStyled(React);
    ub.Panel = makePanel(React, ub);
    ub.HTMLFrame = makeHTMLFrame(React);
    ub.default = ub;
    return ub;
  };
  g.__ubPositioned = positioned;
  g.__ubClass = function (v) {
    if (!v) return "";
    if (typeof v === "string" && registry[v] !== undefined) return v;
    return classFor(toText(v));
  };
})(typeof globalThis !== "undefined" ? globalThis : this);
