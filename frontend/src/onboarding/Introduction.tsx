import { useEffect, useRef, useState, type CSSProperties } from 'react'
import { Shuffle, X } from 'lucide-react'
import { CAST, COLOURS } from '../bots/bits'
import { Bit } from '../bots/Bit'
import { useChief } from '../bots/ChiefContext'
import { Shapes, Swatches } from '../bots/LookPicker'
import { surprise } from '../bots/looks'
import { useLocale } from '../locale'
import { crew, goals, starterShapes, steps } from './steps'
import './introduction.css'

const key = 'kami.introduced'
export const introduced = () => { try { return localStorage.getItem(key) !== null } catch { return true } }

/** The first meeting with Kami. `close` gets the first request, if the user picked one. */
export function Introduction({ close }: { close: (prompt?: string) => void }) {
  const { t } = useLocale()
  const { look, shifts, save } = useChief()
  const dialog = useRef<HTMLDialogElement>(null), next = useRef<HTMLButtonElement>(null)
  const [index, setIndex] = useState(0), [goal, setGoal] = useState<typeof goals[number]>()
  const step = steps[index], last = index === steps.length - 1
  useEffect(() => { dialog.current?.showModal() }, [])
  useEffect(() => { next.current?.focus() }, [index])
  function finish(prompt?: string) {
    try { localStorage.setItem(key, '1') } catch { /* It may greet the user once more. */ }
    close(prompt)
  }
  const shown = last && goal ? { ...look, body: goal.id === 'chat' ? look.body : goal.body } : { ...look, ...step.as }
  return <dialog ref={dialog} className="intro" aria-label={t('Meet Kami')} onCancel={event => { event.preventDefault(); finish() }}>
    <header><button type="button" className="icon-button" aria-label={t('Skip')} title={t('Skip')} onClick={() => finish()}><X size={24} /></button>
      <div className="intro-progress" role="progressbar" aria-label={t('Progress')} aria-valuemin={1} aria-valuemax={steps.length} aria-valuenow={index + 1}><i style={{ width: (index + 1) / steps.length * 100 + '%' }} /></div></header>
    <div className="intro-scene" style={{ '--stage': COLOURS[look.colour][0] } as CSSProperties}>
      <div key={step.id} className="intro-bubble" aria-live="polite"><h1>{t(step.title)}</h1><p>{t(step.text)}</p></div>
      <div className="intro-kami"><Bit look={shown} state={last && goal ? 'done' : step.state} shifts={step.id === 'team' && shifts} size={210} /></div>
      <div key={step.id + '-props'} className={'intro-props intro-' + step.id}>
        {step.cards?.map(card => <div key={card.title} className={'intro-card' + (card.from ? ' from-' + card.from : '')}><strong>{t(card.title)}</strong>{card.detail && <span>{t(card.detail)}</span>}</div>)}
        {step.id === 'team' && crew.map(id => <div key={id} className="intro-member"><Bit look={CAST[id]} state="working" size={84} /></div>)}
        {step.id === 'design' && <><Swatches look={look} t={t} onChange={look => save({ look, shifts })} /><Shapes look={look} bodies={starterShapes} t={t} onChange={look => save({ look, shifts })} />
          <button type="button" className="intro-choice" onClick={() => save({ look: surprise(look), shifts })}><Shuffle size={18} />{t('Surprise me')}</button></>}
        {last && goals.map(item => <button type="button" key={item.id} className="intro-choice" aria-pressed={goal === item} onClick={() => setGoal(item)}><Bit look={{ ...look, body: item.id === 'chat' ? look.body : item.body }} size={40} still />{t(item.label)}</button>)}
      </div>
    </div>
    <footer>{index > 0 && <button type="button" className="intro-back" onClick={() => setIndex(index - 1)}>{t('Back')}</button>}
      <button ref={next} type="button" className="intro-next" disabled={last && !goal} onClick={() => last ? finish(goal?.prompt ? t(goal.prompt) : undefined) : setIndex(index + 1)}>{t(last ? 'Let’s go' : 'Continue')}</button></footer>
  </dialog>
}
