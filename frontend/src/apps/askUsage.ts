import { appPath, type AppRequest } from './bridge.ts'

export type ModelUseCount = { calls: number; inputTokens: number; outputTokens: number; totalTokens: number }
export type ModelUseReport = { last30Days: ModelUseCount; total: ModelUseCount }

/** What an app used of Kami's model with kami.ask. */
export const modelUse = (request: AppRequest, appId: string) => request<ModelUseReport>(appPath(appId) + '/ask-usage')

type Copy = { title: string; none: string; recent: string; total: string; failed: string }
const copy: Record<string, Copy> = {
  en: { title: "Use of Kami's model", none: "This app has not used Kami's model.", recent: 'Last 30 days: {tokens} tokens, model calls: {calls}', total: 'In total: {tokens} tokens, model calls: {calls}', failed: 'Could not load the model use.' },
  'zh-CN': { title: 'Kami 模型用量', none: '此应用尚未使用 Kami 的模型。', recent: '最近 30 天：{tokens} 个 token，模型调用 {calls} 次', total: '总计：{tokens} 个 token，模型调用 {calls} 次', failed: '无法加载模型用量。' },
  'zh-TW': { title: 'Kami 模型用量', none: '此應用程式尚未使用 Kami 的模型。', recent: '最近 30 天：{tokens} 個 token，模型呼叫 {calls} 次', total: '總計：{tokens} 個 token，模型呼叫 {calls} 次', failed: '無法載入模型用量。' },
  es: { title: 'Uso del modelo de Kami', none: 'Esta app no ha usado el modelo de Kami.', recent: 'Últimos 30 días: {tokens} tokens, llamadas al modelo: {calls}', total: 'En total: {tokens} tokens, llamadas al modelo: {calls}', failed: 'No se pudo cargar el uso del modelo.' },
  ja: { title: 'Kami のモデルの使用量', none: 'このアプリは Kami のモデルを使っていません。', recent: '過去 30 日間：{tokens} トークン、モデル呼び出し {calls} 回', total: '合計：{tokens} トークン、モデル呼び出し {calls} 回', failed: 'モデルの使用量を読み込めませんでした。' },
  'pt-BR': { title: 'Uso do modelo do Kami', none: 'Este app não usou o modelo do Kami.', recent: 'Últimos 30 dias: {tokens} tokens, chamadas ao modelo: {calls}', total: 'No total: {tokens} tokens, chamadas ao modelo: {calls}', failed: 'Não foi possível carregar o uso do modelo.' },
  fr: { title: 'Utilisation du modèle de Kami', none: "Cette app n'a pas utilisé le modèle de Kami.", recent: '30 derniers jours : {tokens} jetons, appels au modèle : {calls}', total: 'Au total : {tokens} jetons, appels au modèle : {calls}', failed: "Impossible de charger l'utilisation du modèle." },
  de: { title: 'Nutzung von Kamis Modell', none: 'Diese App hat Kamis Modell nicht genutzt.', recent: 'Letzte 30 Tage: {tokens} Token, Modellaufrufe: {calls}', total: 'Insgesamt: {tokens} Token, Modellaufrufe: {calls}', failed: 'Die Modellnutzung konnte nicht geladen werden.' },
  ko: { title: 'Kami 모델 사용량', none: '이 앱은 Kami의 모델을 사용하지 않았습니다.', recent: '최근 30일: 토큰 {tokens}개, 모델 호출 {calls}회', total: '전체: 토큰 {tokens}개, 모델 호출 {calls}회', failed: '모델 사용량을 불러오지 못했습니다.' },
}
export function modelUseCopy(language: string) { return copy[language] ?? copy.en }

export function modelUseLines(report: ModelUseReport, language: string): string[] {
  const text = modelUseCopy(language)
  if (!report.total.calls) return [text.none]
  const fill = (line: string, use: ModelUseCount) => line
    .replace('{tokens}', use.totalTokens.toLocaleString(language)).replace('{calls}', use.calls.toLocaleString(language))
  return [fill(text.recent, report.last30Days), fill(text.total, report.total)]
}
