import assert from 'node:assert/strict'
import test from 'node:test'
import { connectSetupText, setupNotes } from '../src/connections/setupText.ts'
import { setupInput, setupPath, type ConnectFlow } from '../src/connections/connectChat.ts'

test('the first Google step offers a ready client first, and returns to the guided steps after their error', () => {
  const flow: ConnectFlow = { service: 'google', status: 'setup', step: 'project', fields: [{ id: 'desktopJSON', label: 'File', secret: true, optional: true }, { id: 'projectId', label: 'Project' }] }
  assert.equal(setupPath(flow), 'have')
  assert.equal(setupPath({ ...flow, error: 'choose the JSON file of a Desktop app client, not a Web client' }), 'have')
  assert.equal(setupPath({ ...flow, error: 'Google did not return an active project' }), 'create')
  assert.equal(setupPath({ ...flow, step: 'credentials' }), undefined)
  assert.deepEqual(setupInput(flow, {}).fields.map(field => field.id), ['projectId'], 'the file is never typed')
  assert.equal(setupInput(flow, {}).missing, true)
  assert.equal(setupInput(flow, { projectId: 'p' }).missing, false)
})

test('Google setup distinguishes project checks, owner confirmation and credential sign-in in all languages', () => {
  const labels = ['Google Cloud project ID', 'Temporary Cloud access token', 'I configured Personal mode for this project with its creator account', 'Have credentials', 'Create new']
  assert.match(setupNotes.personal, /confirmation, not API verification/)
  assert.match(setupNotes.credentials, /during sign-in/)
  assert.match(setupNotes.project, /not saved/)
  for (const language of ['zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) {
    for (const text of [...labels, ...Object.values(setupNotes)]) {
      assert.ok(connectSetupText(language, text).trim())
      assert.notEqual(connectSetupText(language, text), text, `${language}: ${text}`)
    }
  }
  assert.equal(connectSetupText('en', labels[0]), labels[0])
  assert.equal(connectSetupText('en', 'Client ID'), 'Client ID')
})


test('saved Google setup errors localize in all nine languages without losing API or HTTP details', async () => {
  const { connectSetupError } = await import('../src/connections/setupErrors.ts')
  const errors = [
    'refresh the current setup step',
    'confirm Personal mode in Google Auth Platform using the account that created the app; this is your confirmation, not API verification',
    'enter the project ID and a temporary Cloud access token from Google Cloud Shell (gcloud auth print-access-token)',
    'Google did not return an active project',
    'enable gmail.googleapis.com in the selected Google project',
    'could not reach Google to check setup; retry with a current Cloud access token',
    'Google setup check returned HTTP 403; check the project, Cloud token and Resource Manager/Service Usage permissions',
    'Google returned an unreadable setup response',
    'choose the JSON file of a Desktop app client, not a Web client',
    'the Desktop JSON must belong to the checked project',
    'the Desktop JSON has no client ID or client secret; download it again from Google',
  ]
  for (const language of ['en', 'zh-CN', 'zh-TW', 'es', 'ja', 'pt-BR', 'fr', 'de', 'ko']) {
    for (const error of errors) {
      const localized = connectSetupError(language, error)
      assert.ok(localized.trim())
      if (language === 'en') assert.equal(localized, error)
      else assert.notEqual(localized, error, `${language}: ${error}`)
    }
    assert.ok(connectSetupError(language, errors[4]).includes('gmail.googleapis.com'))
    assert.ok(connectSetupError(language, errors[6]).includes('403'))
    assert.equal(connectSetupError(language, 'Unknown provider diagnostic'), 'Unknown provider diagnostic')
  }
})
