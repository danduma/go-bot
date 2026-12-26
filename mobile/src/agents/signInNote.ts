import { File, Paths } from 'expo-file-system'
import { SignInNote } from './resume'

const file = new File(Paths.document, 'agent-sign-in.txt')
export const signInNote = new SignInNote({
  read: () => file.exists ? file.textSync() : '',
  write: text => { if (!file.exists) file.create(); file.write(text) },
})
