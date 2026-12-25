import { useEffect, useRef, useState } from 'react'
import { Play, Shuffle } from 'lucide-react'
import { COLOURS, STATES, encode, type BotState, type Character } from './bits'
import { Bit } from './Bit'
import { CHIEF, bodyIds, bodyNames, colourIds, colourNames, stateNames, surprise, tipIds, tipNames, verbIds, verbNames } from './looks'
import { useChief } from './ChiefContext'

type T = (key: string, values?: Record<string, string>) => string
type PickerProps = { look: Character; initial: Character; onChange: (look: Character | undefined) => void; onMove?: () => void; t: T }
export function Swatches({ look, onChange, t }: { look: Character; onChange: (look: Character) => void; t: T }) {
  return <div className="look-colours" role="group" aria-label={t('Color')}>
    {colourIds.map(colour => <button type="button" key={colour} aria-pressed={look.colour === colour} aria-label={t(colourNames[colour])} title={t(colourNames[colour])}
      style={{ background: COLOURS[colour][0] }} onClick={() => onChange({ ...look, colour })} />)}
  </div>
}
export function Shapes({ look, bodies = bodyIds, onChange, t }: { look: Character; bodies?: typeof bodyIds; onChange: (look: Character) => void; t: T }) {
  return <div className="look-shapes" role="group" aria-label={t('Shape')}>
    {bodies.map(body => <button type="button" key={body} aria-pressed={look.body === body} aria-label={t(bodyNames[body])} title={t(bodyNames[body])} onClick={() => onChange({ ...look, body })}>
      <Bit look={{ ...look, body }} size={48} still />
    </button>)}
  </div>
}

/** Everything about a look, for any bot. `initial` is the look that Reset returns to. */
export function LookPicker({ look, initial, onChange, onMove, t }: PickerProps) {
  return <div className="look-picker">
    <div className="look-actions">
      <button type="button" onClick={() => onChange(surprise(look))}><Shuffle size={15} />{t('Surprise me')}</button>
      {encode(look) !== encode(initial) && <button type="button" onClick={() => onChange(undefined)}>{t('Reset to default')}</button>}
    </div>
    <h3>{t('Color')}</h3><Swatches look={look} onChange={onChange} t={t} />
    <h3>{t('Shape')}</h3><Shapes look={look} onChange={onChange} t={t} />
    <h3>{t('Antenna')}</h3>
    <div className="look-chips" role="group" aria-label={t('Antenna')}>{tipIds.map(bit => <button type="button" key={bit} aria-pressed={look.bit === bit} onClick={() => onChange({ ...look, bit })}>{t(tipNames[bit])}</button>)}</div>
    <h3>{t('Signature move')}</h3>
    <div className="look-chips" role="group" aria-label={t('Signature move')}>{verbIds.map(verb => <button type="button" key={verb} aria-pressed={look.verb === verb} onClick={() => { onChange({ ...look, verb }); onMove?.() }}>{t(verbNames[verb])}</button>)}</div>
  </div>
}

function NameField({ t }: { t: T }) {
  const { name, save } = useChief()
  const [draft, setDraft] = useState<string>(), typed = useRef<string>(undefined)
  typed.current = draft
  const keep = () => { if (typed.current !== undefined) save({ name: typed.current }); setDraft(undefined) }
  useEffect(() => () => { if (typed.current !== undefined) save({ name: typed.current }) }, [save])
  return <label className="kami-name">{t('Name')}<input value={draft ?? name} placeholder="Kami" maxLength={40} autoComplete="off" spellCheck={false}
    onChange={event => setDraft(event.target.value)} onBlur={keep} onKeyDown={event => { if (event.key === 'Enter' && !event.nativeEvent.isComposing) event.currentTarget.blur() }} /></label>
}

/** The studio for the main bot. */
export function DesignKami({ t, onIntroduction }: { t: T; onIntroduction: () => void }) {
  const { look, shifts, called, save } = useChief()
  const [state, setState] = useState<BotState>('idle')
  return <section className="kami-studio" aria-labelledby="studio-title">
    <header><h2 id="studio-title" className="settings-section-title">{t('Design your Kami')}</h2>
      <p className="model-muted">{t('The main bot. It runs your chats and gets your work done.')} {t('Its name and look are the same on all your devices.')}</p></header>
    <div className="kami-studio-body">
      <div className="kami-stage" style={{ '--stage': COLOURS[look.colour][0] } as React.CSSProperties}>
        <Bit look={look} state={state} shifts={shifts && state === 'working'} size={232} className="kami-stage-bit" />
        <div className="look-chips" role="group" aria-label={t('Preview state')}>{STATES.map(value => <button type="button" key={value} aria-pressed={state === value} onClick={() => setState(value)}>{t(stateNames[value])}</button>)}</div>
        <label className="kami-shifts"><input type="checkbox" checked={shifts} onChange={event => save({ shifts: event.target.checked })} />{t('Morph into other shapes while working')}</label>
        <button type="button" className="text-button" onClick={onIntroduction}><Play size={15} />{t('Meet {name} again', { name: called })}</button>
      </div>
      <div><NameField t={t} /><LookPicker look={look} initial={CHIEF} t={t} onMove={() => setState('working')} onChange={next => save({ look: next ?? CHIEF })} /></div>
    </div>
  </section>
}
