import { useRef, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { useLocale } from '../locale'
import { readAuthorizationJSON } from './authorizationFile'
import './extensions.css'

/** Chooses a configuration file. Its JSON is the answer, never an attachment. */
export function JSONFile({ busy, primary, onChoose }: { busy?: boolean; primary?: boolean; onChoose: (json: string) => void }) {
  const { t } = useLocale(), input = useRef<HTMLInputElement>(null), [reading, setReading] = useState(false), [error, setError] = useState('')
  return <>
    <input ref={input} className="extension-file-input" aria-hidden="true" tabIndex={-1} type="file" accept=".json,application/json" onChange={async event => {
      const input = event.currentTarget, file = input.files?.[0]
      if (!file) return
      setError(''); setReading(true)
      try { onChoose(await readAuthorizationJSON(file)) }
      catch (error) { setError(error instanceof Error ? error.message : 'Could not read this configuration file.') }
      finally { input.value = ''; setReading(false) }
    }} />
    <button type="button" className={primary ? 'primary-button' : 'model-secondary'} disabled={busy || reading} onClick={() => input.current?.click()}>{busy || reading ? <LoaderCircle size={16} className="extension-auth-spinner" /> : null}{t('Choose JSON file')}</button>
    {error && <p role="alert" className="extension-diagnostic">{t(error)}</p>}
  </>
}
