import { LanguagePicker, useLocale } from '../locale'

export function Language() {
  const { t } = useLocale()
  return <section className="language-settings"><h2 className="settings-section-title">{t('Language')}</h2><LanguagePicker /></section>
}
