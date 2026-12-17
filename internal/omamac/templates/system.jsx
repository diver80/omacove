// System: CPU, memory and disk of this computer, refreshed every 5 seconds.
import { css } from "uebersicht"

export const meta = { title: "System", icon: "⚡", subtitle: "CPU, memory and disk", size: "small" }

export const command = `
if [ "$(uname)" = Darwin ]; then
  n=$(sysctl -n hw.ncpu)
  cpu=$(ps -A -o %cpu= | awk -v n="$n" '{s+=$1} END {printf "%.0f", s/n}')
  total=$(sysctl -n hw.memsize)
  used=$(vm_stat | awk -v ps="$(pagesize)" '/Pages active/ {a=$3} /Pages wired/ {w=$4} /occupied by compressor/ {c=$5} END {printf "%.0f", (a+w+c)*ps}')
  vol=/System/Volumes/Data; [ -d "$vol" ] || vol=/
else
  cpu=$(awk '/^cpu / {u=$2+$4; t=$2+$4+$5; printf "%.0f", u*100/t}' /proc/stat)
  total=$(free -b | awk '/Mem:/ {print $2}')
  used=$(free -b | awk '/Mem:/ {print $3}')
  vol=/
fi
disk=$(df -k "$vol" | awk 'NR==2 {gsub("%",""); print $5}')
printf '{"cpu":%s,"mem":%s,"memTotal":%s,"disk":%s}' "$cpu" "$used" "$total" "$disk"
`
export const refreshFrequency = 5000

const parse = (output) => { try { return JSON.parse(output) } catch (e) { return null } }
const pct = (d) => Math.round((d.mem / d.memTotal) * 100)

export const menubar = ({ output }) => {
  const d = parse(output)
  return d ? `⚡ ${d.cpu}% · ${pct(d)}%` : "⚡ …"
}

export const status = ({ output }) => {
  const d = parse(output)
  if (!d) return "info"
  if (d.cpu > 90 || pct(d) > 92 || d.disk > 95) return "crit"
  if (d.cpu > 70 || pct(d) > 85 || d.disk > 85) return "warn"
  return "ok"
}

export const className = css`
  top: 24px;
  right: 24px;
  width: 250px;
  padding: 14px 16px 16px;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  -webkit-backdrop-filter: blur(20px);
  h3 { margin: 0 0 4px; font-size: 13px; font-weight: 600; color: var(--accent); }
  .row { display: flex; justify-content: space-between; margin-top: 10px; font-size: 12px; color: var(--muted); }
  .row b { color: var(--fg); font-weight: 600; font-variant-numeric: tabular-nums; }
  .bar { height: 5px; margin-top: 5px; border-radius: 3px; background: var(--border); overflow: hidden; }
  .bar > div { height: 100%; border-radius: 3px; transition: width .6s ease; }
`

const tone = (v) => (v >= 90 ? "var(--red)" : v >= 70 ? "var(--yellow)" : "var(--green)")

const Meter = ({ label, value, text }) => (
  <div>
    <div className="row"><span>{label}</span><b>{text}</b></div>
    <div className="bar"><div style={{ width: `${Math.min(100, value)}%`, background: tone(value) }} /></div>
  </div>
)

const gb = (bytes) => (bytes / 1073741824).toFixed(1)

export const render = ({ output, error }) => {
  const d = parse(output)
  if (!d) return <div><h3>⚡ System</h3><div className="row">{error || "…"}</div></div>
  return (
    <div>
      <h3>⚡ System</h3>
      <Meter label="CPU" value={d.cpu} text={`${d.cpu} %`} />
      <Meter label="Memory" value={pct(d)} text={`${gb(d.mem)} / ${gb(d.memTotal)} GB`} />
      <Meter label="Disk" value={d.disk} text={`${d.disk} %`} />
    </div>
  )
}
