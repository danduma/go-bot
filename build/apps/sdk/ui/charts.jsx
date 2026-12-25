import React from 'react'
const { useEffect, useRef, useState } = React
const height = 200, top = 12, bottom = 26

function useWidth() {
  const box = useRef(null), [width, setWidth] = useState(0)
  useEffect(() => {
    const watch = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    watch.observe(box.current)
    return () => watch.disconnect()
  }, [])
  return [box, width]
}
// Round steps, always with zero for bars, so lengths can be compared.
function scale(values, zero) {
  const known = values.filter(Number.isFinite)
  let low = Math.min(...known, ...(zero || !known.length ? [0] : [])), high = Math.max(...known, ...(zero || !known.length ? [0] : []))
  if (low === high) { if (zero) high = low + 1; else { low -= 1; high += 1 } }
  const rough = (high - low) / 4, power = 10 ** Math.floor(Math.log10(rough))
  const step = [1, 2, 5, 10].map(n => n * power).find(n => n >= rough)
  const first = Math.floor(low / step), last = Math.ceil(high / step)
  const ticks = Array.from({ length: last - first + 1 }, (_, n) => Number(((first + n) * step).toPrecision(12)))
  return { ticks, y: value => top + (ticks.at(-1) - value) / (ticks.at(-1) - ticks[0]) * (height - top - bottom) }
}
const plain = value => new Intl.NumberFormat(window.kami?.environment?.language).format(value)

const lastOf = (row, format) => { const value = row.values.findLast(Number.isFinite); return value === undefined ? '' : format(value) }

function Chart({ label, labels, series, format = plain, zero, legend, draw }) {
  const [box, width] = useWidth(), [at, setAt] = useState()
  const { ticks, y } = scale(series.flatMap(row => row.values), zero)
  const left = Math.max(...ticks.map(tick => format(tick).length)) * 7 + 10
  const slot = Math.max(0, width - left - 4) / Math.max(1, labels.length)
  const x = n => left + slot * (n + .5)
  // Only as many dates or names as fit beside each other.
  const every = Math.max(1, Math.ceil((Math.max(0, ...labels.map(text => text.length)) * 7 + 12) / Math.max(1, slot)))
  const shown = at !== undefined && at < labels.length ? at : undefined
  const point = event => {
    const place = Math.floor((event.clientX - event.currentTarget.getBoundingClientRect().left - left) / slot)
    setAt(place >= 0 && place < labels.length ? place : undefined)
  }
  const keys = event => {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0
    if (step) { event.preventDefault(); setAt(Math.max(0, Math.min(labels.length - 1, (shown ?? (step > 0 ? -1 : labels.length)) + step))) }
  }
  return <figure className="k-chart" ref={box}>
    {legend && <div className="k-legend">{series.map((row, n) => <span key={row.name}><i className="k-key" style={{ background: color(n) }} />{row.name} <strong>{lastOf(row, format)}</strong></span>)}</div>}
    <div style={{ position: 'relative' }}>
      <svg role="img" aria-label={label} tabIndex={0} height={height} onPointerMove={point} onPointerDown={point} onPointerLeave={() => setAt(undefined)} onBlur={() => setAt(undefined)} onKeyDown={keys}>
        {width > 0 && <>
          {ticks.map(tick => <g key={tick}><line className="k-chart-grid" x1={left} x2={width} y1={y(tick)} y2={y(tick)} /><text x={left - 8} y={y(tick) + 4} textAnchor="end">{format(tick)}</text></g>)}
          {labels.map((text, n) => n % every === 0 && <text key={n} x={x(n)} y={height - 6} textAnchor="middle">{text}</text>)}
          {draw({ x, y, slot, at: shown, base: y(Math.max(0, ticks[0])) })}
        </>}
      </svg>
      {shown !== undefined && <div className="k-tip" style={x(shown) > width / 2 ? { right: width - x(shown) + 10 } : { left: x(shown) + 10 }}>
        <div className="k-muted">{labels[shown]}</div>
        {series.map((row, n) => <div key={n}>{legend && <i className="k-key" style={{ background: color(n) }} />}{legend && row.name + ' '}<strong>{Number.isFinite(row.values[shown]) ? format(row.values[shown]) : '–'}</strong></div>)}
      </div>}
    </div>
    <table className="k-hidden"><caption>{label}</caption>
      <thead><tr><td />{series.map((row, n) => <th key={n} scope="col">{row.name || label}</th>)}</tr></thead>
      <tbody>{labels.map((text, n) => <tr key={n}><th scope="row">{text}</th>{series.map((row, m) => <td key={m}>{Number.isFinite(row.values[n]) ? format(row.values[n]) : '–'}</td>)}</tr>)}</tbody>
    </table>
  </figure>
}
// Lines beside each other need colours that stay apart, whatever the app's accent is.
const color = n => 'var(--kami-series-' + (n + 1) + ')'

function bar(x, width, from, to) {
  const size = Math.abs(from - to), round = Math.min(4, width / 2, size), way = to < from ? 1 : -1
  return `M${x} ${from}V${to + way * round}Q${x} ${to} ${x + round} ${to}H${x + width - round}Q${x + width} ${to} ${x + width} ${to + way * round}V${from}Z`
}
export function BarChart({ label, data, format }) {
  return <Chart label={label} labels={data.map(row => row.label)} series={[{ values: data.map(row => row.value) }]} format={format} zero draw={({ x, y, slot, at, base }) => {
    const width = Math.max(1, Math.min(28, slot - 2))
    return data.map((row, n) => Number.isFinite(row.value) && row.value !== 0 && <path key={n} d={bar(x(n) - width / 2, width, base, y(row.value))} fill="var(--kami-accent)" opacity={at === undefined || at === n ? 1 : .45} />)
  }} />
}
export function LineChart({ label, labels, series, format }) {
  // More lines than this cannot be told apart. Group the rest, or use several charts.
  if (series.length > 4) throw Error('LineChart shows at most 4 series')
  return <Chart label={label} labels={labels} series={series} format={format} legend={series.length > 1} draw={({ x, y, at }) => <>
    {at !== undefined && <line x1={x(at)} x2={x(at)} y1={top} y2={height - bottom} stroke="var(--kami-muted)" />}
    {series.map((row, n) => {
      const ink = series.length > 1 ? color(n) : 'var(--kami-accent)'
      let pen = 'M'
      const path = row.values.slice(0, labels.length).map((value, m) => {
        if (!Number.isFinite(value)) { pen = 'M'; return '' }
        const part = pen + x(m) + ' ' + y(value); pen = 'L'; return part
      }).join('')
      const dot = at ?? row.values.slice(0, labels.length).findLastIndex(Number.isFinite)
      return <g key={n}><path d={path} fill="none" stroke={ink} strokeWidth={2} strokeLinejoin="round" strokeLinecap="round" />
        {Number.isFinite(row.values[dot]) && <circle cx={x(dot)} cy={y(row.values[dot])} r={4} fill={ink} stroke="var(--kami-canvas)" strokeWidth={2} />}</g>
    })}
  </>} />
}
