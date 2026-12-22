import './desktop/platform'
import { createRoot } from 'react-dom/client'
import { setPlatform } from '../../../frontend/src/platform'
import { CompanionProvider } from '../../../frontend/src/companions/CompanionContext'
import { ThemeProvider } from '../../../frontend/src/layout/Theme'
import { LocaleProvider } from '../../../frontend/src/locale'
import { DesktopRoot } from './desktop/DesktopRoot'
import '@fontsource-variable/inter/wght.css'
import '../../../frontend/src/styles/app.css'
import './desktop/desktop.css'

const root = createRoot(document.getElementById('root')!)
const render = () => root.render(<LocaleProvider><ThemeProvider><CompanionProvider><DesktopRoot /></CompanionProvider></ThemeProvider></LocaleProvider>)
void window.desktop.configuration().then(({ language }) => { setPlatform({ systemLanguage: language }); render() }, render)
