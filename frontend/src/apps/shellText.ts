import type { Language } from '../i18n/languages.cjs'
// Kept with the app pages, like recordStatus, so the shared dictionaries stay as they are.
type Key = 'asks' | 'ok' | 'cancel' | 'open' | 'openLink' | 'problem' | 'details' | 'restart' | 'close' | 'waiting' | 'starting'
const copy: Record<Language, Record<Key, string>> = {
  en: { asks: 'From the app “{app}”', ok: 'OK', cancel: 'Cancel', open: 'Open', openLink: 'Open this page outside Kami?', problem: 'Something went wrong in this app.', details: 'Details', restart: 'Open again', close: 'Close', waiting: 'Waiting for your approval in chat.', starting: 'Opening…' },
  'zh-CN': { asks: '来自应用“{app}”', ok: '好', cancel: '取消', open: '打开', openLink: '要在 Kami 之外打开此网页吗？', problem: '此应用出现问题。', details: '详情', restart: '重新打开', close: '关闭', waiting: '等待你在聊天中批准。', starting: '正在打开…' },
  'zh-TW': { asks: '來自應用程式「{app}」', ok: '好', cancel: '取消', open: '開啟', openLink: '要在 Kami 之外開啟此網頁嗎？', problem: '此應用程式發生問題。', details: '詳細資料', restart: '重新開啟', close: '關閉', waiting: '等待你在聊天中核准。', starting: '正在開啟…' },
  es: { asks: 'De la app «{app}»', ok: 'Aceptar', cancel: 'Cancelar', open: 'Abrir', openLink: '¿Abrir esta página fuera de Kami?', problem: 'Algo ha fallado en esta app.', details: 'Detalles', restart: 'Abrir de nuevo', close: 'Cerrar', waiting: 'Esperando tu aprobación en el chat.', starting: 'Abriendo…' },
  ja: { asks: 'アプリ「{app}」から', ok: 'OK', cancel: 'キャンセル', open: '開く', openLink: 'このページを Kami の外で開きますか？', problem: 'このアプリで問題が発生しました。', details: '詳細', restart: '開き直す', close: '閉じる', waiting: 'チャットでの承認を待っています。', starting: '開いています…' },
  'pt-BR': { asks: 'Do app “{app}”', ok: 'OK', cancel: 'Cancelar', open: 'Abrir', openLink: 'Abrir esta página fora do Kami?', problem: 'Algo deu errado neste app.', details: 'Detalhes', restart: 'Abrir de novo', close: 'Fechar', waiting: 'Aguardando sua aprovação no chat.', starting: 'Abrindo…' },
  fr: { asks: 'De l’app « {app} »', ok: 'OK', cancel: 'Annuler', open: 'Ouvrir', openLink: 'Ouvrir cette page en dehors de Kami ?', problem: 'Un problème est survenu dans cette app.', details: 'Détails', restart: 'Rouvrir', close: 'Fermer', waiting: 'En attente de votre accord dans la conversation.', starting: 'Ouverture…' },
  de: { asks: 'Von der App „{app}“', ok: 'OK', cancel: 'Abbrechen', open: 'Öffnen', openLink: 'Diese Seite außerhalb von Kami öffnen?', problem: 'In dieser App ist etwas schiefgegangen.', details: 'Details', restart: 'Neu öffnen', close: 'Schließen', waiting: 'Wartet auf deine Zustimmung im Chat.', starting: 'Wird geöffnet…' },
  ko: { asks: '앱 ‘{app}’에서', ok: '확인', cancel: '취소', open: '열기', openLink: '이 페이지를 Kami 밖에서 열까요?', problem: '이 앱에 문제가 생겼습니다.', details: '자세히', restart: '다시 열기', close: '닫기', waiting: '채팅에서 승인을 기다리고 있습니다.', starting: '여는 중…' },
}
export function shellText(language: Language, key: Key, app = '') { return (copy[language] ?? copy.en)[key].replace('{app}', () => app) }
