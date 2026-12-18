// Weather: the current weather where you are (wttr.in, no key needed).
import { css } from "uebersicht"

export const meta = { title: "Weather", icon: "⛅", subtitle: "Current weather (wttr.in)", size: "small" }

export const command = (dispatch) =>
  fetch("https://wttr.in/?format=j1")
    .then((r) => (r.ok ? r.text() : Promise.reject(new Error(`HTTP ${r.status}`))))
    .then((output) => dispatch({ type: "UB/COMMAND_RAN", output, error: null }))
    .catch((e) => dispatch({ type: "UB/COMMAND_RAN", output: "", error: String(e) }))
export const refreshFrequency = 15 * 60 * 1000

const parse = (output) => {
  try {
    const d = JSON.parse(output)
    const c = d.current_condition[0]
    const area = d.nearest_area && d.nearest_area[0]
    return {
      temp: c.temp_C,
      feels: c.FeelsLikeC,
      text: c.weatherDesc[0].value,
      code: Number(c.weatherCode),
      wind: c.windspeedKmph,
      place: area ? area.areaName[0].value : "",
      days: (d.weather || []).slice(0, 3).map((w) => ({ date: w.date, min: w.mintempC, max: w.maxtempC })),
    }
  } catch (e) {
    return null
  }
}

const icon = (code) =>
  code === 113 ? "☀️" : code === 116 ? "⛅" : code === 119 || code === 122 ? "☁️" :
  [143, 248, 260].includes(code) ? "🌫️" : code >= 386 ? "⛈️" : code >= 323 && code <= 377 ? "❄️" : "🌧️"

export const menubar = ({ output }) => {
  const w = parse(output)
  return w ? `${icon(w.code)} ${w.temp}°` : ""
}

export const className = css`
  top: 330px;
  right: 24px;
  width: 250px;
  padding: 14px 16px;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  .now { display: flex; align-items: center; gap: 12px; }
  .big { font-size: 34px; font-weight: 300; }
  .sub { font-size: 12px; color: var(--muted); }
  .days { display: flex; justify-content: space-between; margin-top: 12px; font-size: 12px; }
  .days b { color: var(--accent); font-weight: 600; }
`

export const render = ({ output, error }) => {
  const w = parse(output)
  if (!w) return <div className="sub">{error ? "Weather unavailable" : "…"}</div>
  return (
    <div>
      <div className="now">
        <div className="big">{icon(w.code)} {w.temp}°</div>
        <div>
          <div>{w.text}</div>
          <div className="sub">{w.place} · feels {w.feels}° · {w.wind} km/h</div>
        </div>
      </div>
      <div className="days">
        {w.days.map((d) => (
          <div key={d.date}>
            <b>{new Date(d.date).toLocaleDateString([], { weekday: "short" })}</b> {d.min}–{d.max}°
          </div>
        ))}
      </div>
    </div>
  )
}
