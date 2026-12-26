import type { Localized, PluginTutorial } from '../api/extensions'

export function localize(text: Localized, language: string): string {
 return text[language] || text.en
}


export function selectTutorial(items: PluginTutorial[] | undefined, language: string): PluginTutorial | undefined {
 return items?.find(item=>item.language===language) ?? items?.find(item=>item.language==='en') ?? items?.[0]
}

/** Plugins for services that Connections offers too. Those already installed stay, but nobody has to choose between the two. */
const connected = ['google-workspace', 'github']
export const offered = <Entry extends { pluginId: string; package: string }>(entries: Entry[], installed: Record<string, unknown>) =>
 entries.filter(entry => !connected.includes(entry.pluginId) || entry.package in installed)
