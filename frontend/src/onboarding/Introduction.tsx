import { useEffect, useRef, useState, type CSSProperties } from 'react'
import { Shuffle, X } from 'lucide-react'
import { CAST, COLOURS } from '../bots/bits'
import { Bit } from '../bots/Bit'
import { useChief } from '../bots/ChiefContext'
import { Shapes, Swatches } from '../bots/LookPicker'
import { calledName, surprise, tidyName } from '../bots/looks'
import { useLocale } from '../locale'
import { asksForApp, crew, goals, mannerOf, manners, mannerText, starterShapes, steps as allSteps } from './steps'
import './introduction.css'

/** The first meeting with Kami. `close` gets the first request, if the user picked one,
 *  and whether it is for an app.
 *  With `starters` the chat behind it offers first requests itself, so it does not ask here. */
export function Introduction({ close, starters = false }: { close: (prompt?: string, app?: boolean) => void; starters?: boolean }) {
  const { t } = useLocale()
  const { look, shifts, name, personality, save } = useChief()
  const dialog = useRef<HTMLDialogElement>(null), next = useRef<HTMLButtonElement>(null)
  const [index, setIndex] = useState(0), [goal, setGoal] = useState<typeof goals[number]>()
  const [draft, setDraft] = useState(name), called = calledName(tidyName(draft)), field = useRef<HTMLInputElement>(null)
  const manner = mannerOf(personality, t), [own, setOwn] = useState('')
  const steps = starters ? allSteps.filter(step => step.id !== 'start') : allSteps
  const step = steps[index], last = index === steps.length - 1, choosing = step.id === 'start'
  useEffect(() => { dialog.current?.showModal() }, [])
  // A touch keyboard would cover the greeting, so there the user opens it.
  useEffect(() => { (index === 0 && matchMedia('(pointer: fine)').matches ? field : next).current?.focus() }, [index])
  // What the user wrote in Settings stays one of the choices.
  useEffect(() => { if (!manner) setOwn(personality) }, [manner, personality])
  function go(to: number) { save({ name: draft }); setIndex(to) }
  function finish(prompt?: string) { save({ name: draft, introduced: true }); close(prompt, asksForApp(goal?.id)) }
  const shown = choosing && goal ? { ...look, body: goal.id === 'chat' ? look.body : goal.body } : { ...look, ...step.as }
  return <dialog ref={dialog} className="intro" aria-label={t('Meet {name}', { name: called })} onCancel={event => { event.preventDefault(); finish() }}>
    <header><button type="button" className="icon-button" aria-label={t('Skip')} title={t('Skip')} onClick={() => finish()}><X size={24} /></button>
      <div className="intro-progress" role="progressbar" aria-label={t('Progress')} aria-valuemin={1} aria-valuemax={steps.length} aria-valuenow={index + 1}><i style={{ width: (index + 1) / steps.length * 100 + '%' }} /></div></header>
    <div className="intro-scene" style={{ '--stage': COLOURS[look.colour][0] } as CSSProperties}>
      <div key={step.id} className="intro-bubble" aria-live={index ? 'polite' : 'off'}><h1>{t(step.title, { name: called })}</h1><p>{t(step.text)}</p></div>
      <div className="intro-kami"><Bit look={shown} state={choosing && goal ? 'done' : step.state} shifts={step.id === 'team' && shifts} size={210} /></div>
      <div key={step.id + '-props'} className={'intro-props intro-' + step.id}>
        {step.cards?.map(card => <div key={card.title} className={'intro-card' + (card.from ? ' from-' + card.from : '')}><strong>{t(card.title)}</strong>{card.detail && <span>{t(card.detail)}</span>}</div>)}
        {step.id === 'team' && crew.map(id => <div key={id} className="intro-member"><Bit look={CAST[id]} state="working" size={84} /></div>)}
        {step.id === 'hello' && <input ref={field} className="intro-name" aria-label={t('Name')} placeholder="Kami" maxLength={40} autoComplete="off" spellCheck={false} value={draft} onChange={event => setDraft(event.target.value)}
          onKeyDown={event => { if (event.key === 'Enter' && !event.nativeEvent.isComposing && event.keyCode !== 229) { event.preventDefault(); go(1) } }} />}
        {step.id === 'manner' && <><div key={manner?.id ?? 'own'} className="intro-card from-kami" aria-live="polite"><strong>{manner ? t(manner.sample) : own}</strong></div>
          <div className="intro-manners" role="group" aria-label={t('Personality')}>
            {own && <button type="button" className="intro-choice" aria-pressed={!manner} onClick={() => save({ personality: own })}>{t('My own words')}</button>}
            {manners.map(item => <button type="button" key={item.id} className="intro-choice" aria-pressed={manner === item} onClick={() => save({ personality: mannerText(item, t) })}>{t(item.label)}</button>)}</div></>}
        {step.id === 'design' && <><Swatches look={look} t={t} onChange={look => save({ look })} /><Shapes look={look} bodies={starterShapes} t={t} onChange={look => save({ look })} />
          <button type="button" className="intro-choice" onClick={() => save({ look: surprise(look) })}><Shuffle size={18} />{t('Surprise me')}</button></>}
        {choosing && goals.map(item => <button type="button" key={item.id} className="intro-choice" aria-pressed={goal === item} onClick={() => setGoal(item)}><Bit look={{ ...look, body: item.id === 'chat' ? look.body : item.body }} size={40} still />{t(item.label)}</button>)}
      </div>
    </div>
    <footer>{index > 0 && <button type="button" className="intro-back" onClick={() => go(index - 1)}>{t('Back')}</button>}
      <button ref={next} type="button" className="intro-next" disabled={choosing && !goal} onClick={() => last ? finish(goal?.prompt ? t(goal.prompt) : undefined) : go(index + 1)}>{t(last ? 'Let’s go' : 'Continue')}</button></footer>
  </dialog>
}
