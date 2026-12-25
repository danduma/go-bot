import { appPath, type AppRequest } from './bridge.ts'

export type AppJob = { name: string; nextRunAt?: string; lastRunAt?: string; lastError?: string }

/** The scripts that an app runs at set times. An app from the market has none. */
export const appJobs = async (request: AppRequest, appId: string) => (await request<{ jobs: AppJob[] }>(appPath(appId) + '/jobs')).jobs

type Copy = { title: string; none: string; last: string; never: string; next: string; notPlanned: string; error: string; failed: string }
const copy: Record<string, Copy> = {
  en: { title: 'Automatic jobs', none: 'This app runs nothing by itself.', last: 'Last run: {time}', never: 'Has not run yet', next: 'Next run: {time}', notPlanned: 'No next run', error: 'Last error: {error}', failed: 'Could not load the jobs.' },
  'zh-CN': { title: '自动任务', none: '此应用没有自动运行的任务。', last: '上次运行：{time}', never: '尚未运行', next: '下次运行：{time}', notPlanned: '没有下次运行', error: '上次错误：{error}', failed: '无法加载任务。' },
  'zh-TW': { title: '自動工作', none: '此應用程式沒有自動執行的工作。', last: '上次執行：{time}', never: '尚未執行', next: '下次執行：{time}', notPlanned: '沒有下次執行', error: '上次錯誤：{error}', failed: '無法載入工作。' },
  es: { title: 'Tareas automáticas', none: 'Esta app no ejecuta nada por sí sola.', last: 'Última ejecución: {time}', never: 'Aún no se ha ejecutado', next: 'Próxima ejecución: {time}', notPlanned: 'Sin próxima ejecución', error: 'Último error: {error}', failed: 'No se pudieron cargar las tareas.' },
  ja: { title: '自動ジョブ', none: 'このアプリが自動で実行するものはありません。', last: '前回の実行：{time}', never: 'まだ実行されていません', next: '次回の実行：{time}', notPlanned: '次回の実行はありません', error: '前回のエラー：{error}', failed: 'ジョブを読み込めませんでした。' },
  'pt-BR': { title: 'Tarefas automáticas', none: 'Este app não executa nada sozinho.', last: 'Última execução: {time}', never: 'Ainda não foi executada', next: 'Próxima execução: {time}', notPlanned: 'Sem próxima execução', error: 'Último erro: {error}', failed: 'Não foi possível carregar as tarefas.' },
  fr: { title: 'Tâches automatiques', none: "Cette app n'exécute rien toute seule.", last: 'Dernière exécution : {time}', never: 'Pas encore exécutée', next: 'Prochaine exécution : {time}', notPlanned: 'Aucune prochaine exécution', error: 'Dernière erreur : {error}', failed: 'Impossible de charger les tâches.' },
  de: { title: 'Automatische Aufgaben', none: 'Diese App führt nichts von selbst aus.', last: 'Letzter Lauf: {time}', never: 'Noch nicht gelaufen', next: 'Nächster Lauf: {time}', notPlanned: 'Kein nächster Lauf', error: 'Letzter Fehler: {error}', failed: 'Die Aufgaben konnten nicht geladen werden.' },
  ko: { title: '자동 작업', none: '이 앱이 자동으로 실행하는 작업이 없습니다.', last: '마지막 실행: {time}', never: '아직 실행되지 않음', next: '다음 실행: {time}', notPlanned: '다음 실행 없음', error: '마지막 오류: {error}', failed: '작업을 불러오지 못했습니다.' },
}
export function jobsCopy(language: string) { return copy[language] ?? copy.en }

/** Times are in the reader's own time zone unless one is given. */
export function jobSummary(job: AppJob, language: string, timeZone?: string): { times: string[]; error?: string } {
  const text = jobsCopy(language)
  const time = (line: string, at: string) => line.replace('{time}', new Date(at).toLocaleString(language, { year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZone }))
  return {
    times: [job.lastRunAt ? time(text.last, job.lastRunAt) : text.never, job.nextRunAt ? time(text.next, job.nextRunAt) : text.notPlanned],
    // A function, because an error may contain "$&", which replace would fill in.
    error: job.lastError ? text.error.replace('{error}', () => job.lastError!) : undefined,
  }
}
