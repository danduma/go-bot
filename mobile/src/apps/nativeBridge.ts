import { liveSDKScript } from '../../../build/apps/sdk/live.ts'
/** Reuse the Host's injected SDK, before any author module reads window.kami. */
export function nativeStartScript(html: string) {
  const runtime = /<head[^>]*>\s*<script>([\s\S]*?)<\/script>/i.exec(html)?.[1] ?? ''
  return `window.ReactNativeWebView={postMessage:text=>window.kamiNative.postMessage(text)};
window.kamiNative.onmessage=event=>{try{window.kamiReceive?.(JSON.parse(event.data))}catch{}};
${runtime}
${liveSDKScript}`
}
