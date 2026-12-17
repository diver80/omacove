// Clock: time and date in the language of the system. No command: init ticks.
import { css } from "uebersicht"

export const meta = { title: "Clock", icon: "🕐", subtitle: "Time and date", size: "small" }

export const initialState = { now: Date.now() }

export const init = (dispatch) => {
  dispatch({ type: "TICK", now: Date.now() })
  setInterval(() => dispatch({ type: "TICK", now: Date.now() }), 5000)
}

export const updateState = (event, previous) =>
  event.type === "TICK" ? { now: event.now } : previous

export const className = css`
  top: 24px;
  left: 28px;
  color: var(--fg);
  text-shadow: 0 1px 12px rgba(0, 0, 0, .35);
  .time { font-size: 64px; font-weight: 200; letter-spacing: -2px; line-height: 1; font-variant-numeric: tabular-nums; }
  .date { margin-top: 6px; font-size: 15px; color: var(--accent); font-weight: 500; }
`

export const render = ({ now }) => {
  const d = new Date(now)
  return (
    <div>
      <div className="time">{d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</div>
      <div className="date">{d.toLocaleDateString([], { weekday: "long", day: "numeric", month: "long" })}</div>
    </div>
  )
}
