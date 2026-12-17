// Battery: charge, power source and time left.
import { css } from "uebersicht"

export const meta = { title: "Battery", icon: "🔋", subtitle: "Charge and power source", size: "small" }

export const command = `
if [ "$(uname)" = Darwin ]; then
  pmset -g batt
else
  b=$(ls -d /sys/class/power_supply/BAT* 2>/dev/null | head -n1)
  [ -n "$b" ] && echo "'$(cat $b/status)' $(cat $b/capacity)%; $(cat $b/status | tr A-Z a-z)"
fi
`
export const refreshFrequency = 30000

const parse = (output) => {
  const pct = (output.match(/(\d+)%/) || [])[1]
  if (!pct) return null
  return {
    pct: Number(pct),
    source: (output.match(/'([^']+)'/) || [])[1] || "",
    state: (output.match(/\d+%;\s*([^;]+);/) || [])[1] || "",
    remaining: (output.match(/(\d+:\d+) remaining/) || [])[1] || "",
  }
}

export const menubar = ({ output }) => {
  const b = parse(output)
  return b ? `${b.pct < 20 ? "🪫" : "🔋"} ${b.pct}%` : ""
}

export const status = ({ output }) => {
  const b = parse(output)
  if (!b) return "info"
  return b.pct < 10 ? "crit" : b.pct < 20 ? "warn" : "ok"
}

export const className = css`
  top: 180px;
  right: 24px;
  width: 250px;
  padding: 14px 16px;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  .pct { font-size: 30px; font-weight: 600; font-variant-numeric: tabular-nums; }
  .sub { font-size: 12px; color: var(--muted); }
  .bar { height: 8px; margin: 10px 0 6px; border-radius: 4px; background: var(--border); overflow: hidden; }
  .bar > div { height: 100%; border-radius: 4px; }
`

export const render = ({ output }) => {
  const b = parse(output)
  if (!b) return <div className="sub">No battery</div>
  const color = b.pct < 10 ? "var(--red)" : b.pct < 20 ? "var(--yellow)" : "var(--green)"
  return (
    <div>
      <div className="pct">🔋 {b.pct} %</div>
      <div className="bar"><div style={{ width: `${b.pct}%`, background: color }} /></div>
      <div className="sub">
        {b.source}{b.state ? ` · ${b.state}` : ""}{b.remaining && b.remaining !== "0:00" ? ` · ${b.remaining} h` : ""}
      </div>
    </div>
  )
}
