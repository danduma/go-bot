import { useState } from 'react'
import { COLOURS, STATES, encode, type BotState, type Character } from './bits'
import { Bit } from './Bit'
import { CHIEF, bodyIds, bodyNames, colourIds, colourNames, stateNames } from './looks'
import { useChief } from './ChiefContext'

type T = (key: string) => string
/** Colour and shape, for any bot. `initial` is the look that Reset returns to. */
export function LookPicker({ look, initial, onChange, t }: { look: Character; initial: Character; onChange: (look: Character | undefined) => void; t: T }) {
  return <div className="look-picker">
    <div className="look-heading"><span>{t('Color')}</span>{encode(look) !== encode(initial) && <button type="button" className="look-reset" onClick={() => onChange(undefined)}>{t('Reset to default')}</button>}</div>
    <div className="look-colours" role="group" aria-label={t('Color')}>
      {colourIds.map(colour => <button type="button" key={colour} aria-pressed={look.colour === colour} aria-label={t(colourNames[colour])} title={t(colourNames[colour])}
        style={{ background: COLOURS[colour][0], color: COLOURS[colour][1] }} onClick={() => onChange({ ...look, colour })} />)}
    </div>
    <div className="look-heading"><span>{t('Shape')}</span></div>
    <div className="look-shapes" role="group" aria-label={t('Shape')}>
      {bodyIds.map(body => <button type="button" key={body} aria-pressed={look.body === body} aria-label={t(bodyNames[body])} title={t(bodyNames[body])} onClick={() => onChange({ ...look, body })}>
        <Bit look={{ ...look, body }} size={48} still />
      </button>)}
    </div>
  </div>
}

export function ChiefSettings({ t }: { t: T }) {
  const { look, shifts, save } = useChief()
  const [state, setState] = useState<BotState>('idle')
  return <section className="chief-settings" aria-labelledby="chief-title">
    <header><h2 id="chief-title" className="settings-section-title">{t('Chief of staff')}</h2>
      <p className="model-muted">{t('The main bot. It runs your chats and coordinates your teams.')} {t('Your choice is saved only on this device.')}</p></header>
    <div className="chief-preview">
      <Bit look={look} state={state} shifts={shifts} size={168} className="chief-preview-bit" />
      <div><span className="model-muted">{t('Preview state')}</span>
        <div className="chief-states">{STATES.map(value => <button type="button" key={value} aria-pressed={state === value} onClick={() => setState(value)}>{t(stateNames[value])}</button>)}</div>
        <label className="chief-shifts"><input type="checkbox" checked={shifts} onChange={event => save({ look, shifts: event.target.checked })} />{t('Morph into other shapes while working')}</label>
      </div>
    </div>
    <LookPicker look={look} initial={CHIEF} t={t} onChange={next => save({ look: next ?? CHIEF, shifts })} />
  </section>
}

/** A folded picker for forms. */
export function LookField({ look, initial, onChange, t }: Parameters<typeof LookPicker>[0]) {
  return <details className="look-field"><summary><Bit look={look} size={64} /><span>{t('Change avatar')}</span></summary>
    <LookPicker look={look} initial={initial} onChange={onChange} t={t} /></details>
}
