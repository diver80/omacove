// Focus: a 25-minute timer. Buttons dispatch events; updateState keeps the timer.
import { css } from "uebersicht"

export const meta = { title: "Focus", icon: "⏱️", subtitle: "25-minute focus timer", size: "small" }

const LENGTH = 25 * 60 * 1000

export const initialState = { endsAt: 0, now: Date.now(), done: 0 }

export const init = (dispatch) => setInterval(() => dispatch({ type: "TICK", now: Date.now() }), 1000)

export const updateState = (event, s) => {
  switch (event.type) {
    case "START": return { ...s, endsAt: Date.now() + LENGTH, now: Date.now() }
    case "STOP": return { ...s, endsAt: 0 }
    case "TICK":
      if (!s.endsAt) return s
      if (event.now >= s.endsAt) return { ...s, endsAt: 0, now: event.now, done: s.done + 1 }
      return { ...s, now: event.now }
    default: return s
  }
}

const left = (s) => Math.max(0, s.endsAt - s.now)
const mmss = (ms) => {
  const t = Math.ceil(ms / 1000)
  return `${String(Math.floor(t / 60)).padStart(2, "0")}:${String(t % 60).padStart(2, "0")}`
}

export const menubar = (s) => (s.endsAt ? `⏱️ ${mmss(left(s))}` : "⏱️")

export const className = css`
  bottom: 120px;
  right: 24px;
  width: 210px;
  padding: 16px;
  text-align: center;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  .time { font-size: 40px; font-weight: 300; font-variant-numeric: tabular-nums; }
  .sub { font-size: 11px; color: var(--muted); margin-bottom: 10px; }
  button { font: inherit; font-size: 12px; padding: 6px 14px; border-radius: 8px; border: 0; cursor: pointer;
    background: var(--accent); color: var(--bg); font-weight: 600; }
  button.stop { background: var(--surface); color: var(--fg); }
`

export const render = (s, dispatch) => (
  <div>
    <div className="time">{mmss(s.endsAt ? left(s) : LENGTH)}</div>
    <div className="sub">{s.done} done today</div>
    {s.endsAt
      ? <button className="stop" onClick={() => dispatch({ type: "STOP" })}>Stop</button>
      : <button onClick={() => dispatch({ type: "START" })}>Start focus</button>}
  </div>
)
