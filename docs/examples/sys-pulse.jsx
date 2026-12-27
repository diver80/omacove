// System Pulse: load, disk and uptime, refreshed every 15 seconds.
// A data widget (docs/EXCHANGE.md): its command prints the omacove-data/1 JSON (status, badge, metrics,
// rows), and `omacove export --owl sys-pulse.jsx` turns it into sys-pulse.owl for omalauncher.
import { css, run } from "uebersicht"
import { refresh } from "omacove"

export const meta = {
  title: "System Pulse",
  icon: "⚡",
  subtitle: "Load, disk and uptime",
  size: "medium",
  vault: [],
  data: "omacove-data/1",
  strings: { de: { subtitle: "Last, Speicher und Laufzeit", refresh: "Neu laden" } },
  // the exported widget's buttons (OmaCove draws what render() below draws)
  actions: [{ id: "monitor", label: "Monitor", command: "top", terminal: true }],
}

// macOS and Linux; on Android, OWL's cmd() runs the Linux branch in omalauncher's Arch proot.
export const command = `
if [ "$(uname)" = Darwin ]; then
  read _ l1 _ < <(sysctl -n vm.loadavg); n=$(sysctl -n hw.ncpu)
  boot=$(sysctl -n kern.boottime | awk -F'[ ,]+' '{print $4}'); s=$(( $(date +%s) - boot ))
  vol=/System/Volumes/Data; [ -d "$vol" ] || vol=/
else
  read l1 _ < /proc/loadavg; n=$(nproc); s=$(cut -d. -f1 /proc/uptime); vol=/
fi
lp=$(awk -v l="$l1" -v n="$n" 'BEGIN { p = l / n * 100; if (p > 100) p = 100; printf "%d", p }')
dp=$(df -P "$vol" | awk 'NR == 2 { gsub("%", "", $5); print $5 }')
up=$(awk -v s="$s" 'BEGIN { d = int(s / 86400); h = int(s % 86400 / 3600); m = int(s % 3600 / 60); if (d > 0) printf "%dd %dh", d, h; else printf "%dh %dm", h, m }')
st=ok; [ "$dp" -gt 80 ] && st=warn; [ "$dp" -gt 90 ] && st=crit
printf '{"status":"%s","badge":"Load %s · %s%%","metrics":[{"label":"Load Avg (1m)","value":"%s","unit":"cores","status":"ok","progress":%s},{"label":"Root Disk Used","value":"%s%%","unit":"SSD","status":"%s","progress":%s}],"rows":[{"title":"System Uptime","detail":"%s","status":"ok"},{"title":"Architecture","detail":"%s","status":"info"}]}' "$st" "$l1" "$dp" "$l1" "$lp" "$dp" "$st" "$dp" "$up" "$(uname -m)"
`
export const refreshFrequency = 15000

const parse = (output) => { try { return JSON.parse(output) } catch (e) { return null } }
const tone = (s) => ({ crit: "var(--red)", warn: "var(--yellow)", info: "var(--blue)" })[s] || "var(--green)"

// Only on the desktop side: the menu bar text and the status dot in the sidebar.
export const menubar = ({ output }) => `⚡ ${parse(output)?.badge ?? "…"}`
export const status = ({ output }) => parse(output)?.status ?? "info"

export const className = css`
  top: 24px;
  right: 24px;
  width: 340px;
  padding: 14px 16px;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  header { display: flex; align-items: center; gap: 8px; }
  header div { flex: 1; }
  h3 { margin: 0; font-size: 13px; }
  small { color: var(--muted); font-size: 11px; }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin: 10px 0; }
  .value { font-size: 18px; font-weight: 700; }
  .bar { height: 4px; border-radius: 2px; background: var(--border); }
  .bar > div { height: 100%; border-radius: 2px; }
  .row { display: flex; gap: 8px; font-size: 12px; }
  .row span:nth-child(2) { flex: 1; }
  button { margin: 10px 8px 0 0; }
`

export const render = ({ output }) => {
  const p = parse(output) ?? { metrics: [], rows: [] }
  return (
    <div>
      <header>
        <span>⚡</span>
        <div><h3>System Pulse</h3><small>Load, disk and uptime</small></div>
        <small style={{ color: tone(p.status) }}>{p.badge ?? "…"}</small>
      </header>
      <div className="grid">
        {p.metrics.map((m) => (
          <div key={m.label}>
            <small>{m.label}</small>
            <div><span className="value">{m.value}</span> <small>{m.unit}</small></div>
            <div className="bar"><div style={{ width: `${m.progress ?? 0}%`, background: tone(m.status) }} /></div>
          </div>
        ))}
      </div>
      {p.rows.map((r) => (
        <div className="row" key={r.title}>
          <span style={{ color: tone(r.status) }}>●</span><span>{r.title}</span><small>{r.detail}</small>
        </div>
      ))}
      <button onClick={() => run("open -a 'Activity Monitor' || xdg-terminal-exec top")}>Monitor</button>
      <button onClick={() => refresh()}>Refresh</button>
    </div>
  )
}
