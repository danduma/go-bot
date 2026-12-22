import { Appearance } from 'react-native'
import { File, Paths } from 'expo-file-system'
import { reloadAppAsync } from 'expo'
import { darkColor } from './darkColor'

export type ThemeChoice = 'system' | 'light' | 'dark'
const preference = new File(Paths.document, 'theme.txt')

function saved(): ThemeChoice {
  try {
    const value = preference.exists ? preference.textSync().trim() : ''
    return value === 'light' || value === 'dark' ? value : 'system'
  } catch { return 'system' }
}

// Colours are fixed when the app starts, so styles can stay constants.
// Choosing another theme restarts the JavaScript app.
export const themeChoice = saved()
if (themeChoice !== 'system') Appearance.setColorScheme(themeChoice)
export const dark = themeChoice === 'dark' || themeChoice === 'system' && Appearance.getColorScheme() === 'dark'

/** babel-theme-colors wraps every colour literal in the app with this. */
export const tone = (color: string) => dark ? darkColor(color) : color

export function chooseTheme(next: ThemeChoice) {
  if (!preference.exists) preference.create()
  preference.write(next)
  Appearance.setColorScheme(next === 'system' ? 'unspecified' : next)
  void reloadAppAsync('Theme changed')
}
