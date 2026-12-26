import { memo, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type Ref, type RefObject } from 'react'
import { ArrowUp, FileText, LoaderCircle, Mic, Plus, Square, X } from 'lucide-react'
import { useLocale } from '../locale'
import { addMessageFiles, clipboardMessageFiles, isMessageImage } from './attachments'
import { Drafts, joinText, MessageIds, storedDrafts } from './drafts'
import { platform } from '../platform'
import { DraftTags } from '../topics/MentionText'
import type { MessageQuote } from './marks'
import { Quote } from './MessageParts'
import { MentionList, useMentions } from './MentionList'
import { useListening, voiceAvailable } from './voice'
import { joinSpeech } from './voiceStream'

export const drafts = new Drafts<{ text: string; files: File[]; replyTo?: MessageQuote }>(storedDrafts(platform.storage + '-draft/', () => localStorage))
export const messageIds = new MessageIds()

/** What the chat puts into the message box. */
export type ComposerHandle = { append: (text: string) => void; restore: (text: string) => void; suggest: (text: string, others: string[]) => void; quote: (message: MessageQuote) => void; stopDictation: () => void }

/** The message box owns its text, so typing and streaming do not render each other. */
export const Composer = memo(function Composer({ handle, input: box, draftKey, blocked, submitting, generating, stopping, deliver, stop, onProblem, onResize }: {
  handle: Ref<ComposerHandle>; input: RefObject<HTMLTextAreaElement | null>; draftKey: string
  blocked: boolean; submitting: boolean; generating: boolean; stopping: boolean
  deliver: (text: string, files: File[], tapped: number, replyTo?: MessageQuote) => Promise<boolean>; stop: () => void
  onProblem: (message: string) => void; onResize: () => void
}) {
  const { t, language } = useLocale()
  const [input, setInput] = useState(() => drafts.get(draftKey)?.text ?? '')
  const [files, setFiles] = useState<File[]>(() => drafts.get(draftKey)?.files ?? [])
  const [replyTo, setReplyTo] = useState(() => drafts.get(draftKey)?.replyTo)
  const [fileIssues, setFileIssues] = useState<ReturnType<typeof addMessageFiles>['issues']>([])
  const filePicker = useRef<HTMLInputElement>(null)
  useEffect(() => { drafts.keep(draftKey, input || files.length || replyTo ? { text: input, files, ...(replyTo && { replyTo }) } : undefined) }, [draftKey, input, files, replyTo])
  // Also reaches a chat that was closed and opened again while its message was on the way.
  useEffect(() => drafts.subscribe((chat, sent, returned) => {
    if (chat !== draftKey) return
    if (returned) { setInput(returned.text); setFiles(returned.files); setReplyTo(returned.replyTo) }
    if (sent === undefined) return
    setInput(value => value === sent ? '' : value)
    setFiles([])
    setReplyTo(undefined)
    setFileIssues([])
  }), [draftKey])
  useLayoutEffect(onResize, [files.length, replyTo, onResize])

  function addFiles(incoming: File[]) {
    if (!incoming.length || submitting) return
    const next = addMessageFiles(files, incoming)
    setFiles(next.files)
    setFileIssues(next.issues)
  }

  const mentions = useMentions(input, setInput, box)

  const beforeDictation = useRef('')
  const dictation = useListening(language, {
    onText: text => setInput(joinSpeech(beforeDictation.current, text)),
    onProblem, onEnd: () => box.current?.focus({ preventScroll: true }),
  })

  useImperativeHandle(handle, () => ({
    append: text => setInput(value => joinText(value, text)),
    restore: text => setInput(value => value || text),
    // Another suggestion takes the place of an untouched one. The user's own words stay.
    suggest: (text, others) => setInput(value => others.includes(value.trim()) ? text : joinText(value, text)),
    quote: setReplyTo,
    stopDictation: dictation.cancel,
  }), [dictation.cancel])

  const pressed = useRef(0)
  async function submit(tapped: number) {
    if ((!input.trim() && !files.length) || submitting || blocked) return
    dictation.cancel()
    if (files.length) { // An upload can take a while; its files stay visible here.
      if (await deliver(input.trim(), files, tapped, replyTo)) drafts.sent(draftKey, input)
      return
    }
    // Text leaves the box at once, and returns only if it cannot be sent.
    drafts.sent(draftKey, input)
    if (!await deliver(input.trim(), files, tapped, replyTo)) drafts.giveBack(draftKey, { text: input, files, ...(replyTo && { replyTo }) })
  }

  const written = Boolean(input.trim() || files.length)
  return (
    <form className="composer" onSubmit={event => { event.preventDefault(); void submit(pressed.current || event.timeStamp); pressed.current = 0 }}
      onPaste={event => {
        const incoming = clipboardMessageFiles(event.clipboardData)
        if (!incoming.length) return
        event.preventDefault()
        addFiles(incoming)
      }}>
      <input type="file" multiple hidden ref={filePicker} onChange={event => {
        addFiles(Array.from(event.currentTarget.files ?? []))
        event.currentTarget.value = ''
        box.current?.focus()
      }} />
      {replyTo && <Quote quote={replyTo} onRemove={() => { setReplyTo(undefined); box.current?.focus() }} />}
      {files.length > 0 && <ul className="draft-files" aria-label={t('Attachments to send')}>
        {files.map((file, index) => <li key={file.name + ':' + file.lastModified + ':' + index}>
          <DraftFilePreview file={file} />
          <span className="draft-file-label"><strong title={file.name}>{file.name}</strong>
            <small>{file.size >= 1048576 ? (file.size / 1048576).toFixed(1) + ' MB' : Math.max(1, Math.round(file.size / 1024)) + ' KB'}</small>
          </span>
          <button type="button" disabled={submitting} aria-label={t('Remove {name}', { name: file.name })} onClick={() => {
            setFiles(current => current.filter((_, i) => i !== index))
            setFileIssues([])
          }}><X size={15} /></button>
        </li>)}
      </ul>}
      {fileIssues.length > 0 && <p role="alert" className="feedback attachment-error">{fileIssues.map(issue => t(issue.message, issue.values)).join(' ')}</p>}
      <DraftTags text={input} />
      <MentionList mentions={mentions} />
      <label className="sr-only" htmlFor="message">{t('Message')}</label>
      <textarea id="message" ref={box} value={input} rows={2} placeholder={t('Ask anything…')}
        onChange={event => { setInput(event.target.value); mentions.follow(event.target) }} onSelect={event => mentions.follow(event.currentTarget)} onBlur={mentions.close} {...mentions.field}
        onKeyDown={event => {
          if (!event.nativeEvent.isComposing && event.keyCode !== 229 && mentions.key(event.key, event.shiftKey)) { event.preventDefault(); event.stopPropagation(); return }
          if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing && event.keyCode !== 229) {
            event.preventDefault()
            void submit(event.timeStamp)
          }
        }}
      />
      <div className="composer-actions">
        <div className="composer-tools">
          <button type="button" className="attachment-button" aria-label={t('Add attachments')} title={t('Add attachments')}
            disabled={submitting} onClick={() => filePicker.current?.click()}><Plus size={21} /></button>
        </div>
        <div className="composer-submit">
          {generating && <button className="stop-generation" type="button" title={t('Stop generating')}
            aria-label={t('Stop generating')} disabled={stopping} onClick={stop}>
            {stopping ? <LoaderCircle className="spinner" size={16} /> : <Square size={15} />}
          </button>}
          {/* The send button takes the place of the microphone when there is something to send. */}
          {voiceAvailable && (!written && !submitting || dictation.listening) && <button type="button" className="voice-button" aria-label={t(dictation.listening ? 'Stop dictation' : 'Dictate')} title={t(dictation.listening ? 'Stop dictation' : 'Dictate')} aria-pressed={dictation.listening} disabled={submitting}
            onClick={() => { if (dictation.listening) dictation.stop(); else { onProblem(''); beforeDictation.current = input.trim(); dictation.start() } }}><Mic size={18} /></button>}
          {(!voiceAvailable || written || submitting) && <button className="send-button" type="submit" aria-label={t('Send message')} onClick={event => { pressed.current = event.timeStamp }}
            disabled={!written || submitting || blocked}>
            {submitting ? <LoaderCircle className="spinner" size={20} /> : <ArrowUp size={21} />}
          </button>}
        </div>
      </div>
    </form>
  )
})

function DraftFilePreview({ file }: { file: File }) {
  const [src, setSrc] = useState('')
  useEffect(() => {
    if (!isMessageImage(file)) return
    const url = URL.createObjectURL(file)
    setSrc(url)
    return () => URL.revokeObjectURL(url)
  }, [file])
  return <span className="draft-file-preview">{isMessageImage(file) && src
    ? <img src={src} alt="" onError={() => setSrc('')} />
    : <FileText size={17} aria-hidden="true" />}</span>
}
