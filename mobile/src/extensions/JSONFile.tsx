import { useState } from 'react'
import * as DocumentPicker from 'expo-document-picker'
import { File } from 'expo-file-system'
import { readAuthorizationJSON } from '../../../frontend/src/extensions/authorizationFile'
import { useLocale } from '../locale'
import { Button, Hint } from '../ui'

const unreadable = 'Could not read this configuration file.'

// Every type is offered: files saved from a message often lose their JSON type,
// and the picker would grey them out.
async function pick() {
  const selected = await DocumentPicker.getDocumentAsync({ copyToCacheDirectory: true }).catch(() => { throw Error(unreadable) })
  if (selected.canceled) return
  const copy = new File(selected.assets[0].uri)
  try { return await readAuthorizationJSON({ size: copy.size, text: () => copy.text() }) }
  // The copy holds a secret.
  finally { if (copy.exists) copy.delete() }
}

/** Chooses a configuration file. Its JSON is the answer, never an attachment. */
export function JSONFile({ busy, onChoose }: { busy?: boolean; onChoose: (json: string) => void }) {
  const { t } = useLocale(), [reading, setReading] = useState(false), [error, setError] = useState('')
  async function choose() {
    setError(''); setReading(true)
    try { const json = await pick(); if (json) onChoose(json) }
    catch (error) { setError(error instanceof Error ? error.message : unreadable) }
    finally { setReading(false) }
  }
  return <>
    <Button primary label={t('Choose JSON file')} busy={busy || reading} onPress={() => void choose()} />
    <Hint error>{error ? t(error) : undefined}</Hint>
  </>
}
