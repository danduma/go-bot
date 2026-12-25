// Every rule is inside :where(), so one plain class of the app is enough to change it.
const css = `
:where(html){color-scheme:var(--kami-scheme,light);--kami-series-1:#257de0;--kami-series-2:#f47230;--kami-series-3:#00b894;--kami-series-4:#f2a600}
:where(html[data-kami-theme=dark]){--kami-series-1:#338ced;--kami-series-2:#e76624;--kami-series-3:#00a888;--kami-series-4:#d28e05}
:where(body){margin:0;background:var(--kami-canvas,#fff);color:var(--kami-ink,#202024);font-family:system-ui,-apple-system,'Segoe UI',Roboto,'Noto Sans',sans-serif;font-size:1rem;line-height:1.5;-webkit-font-smoothing:antialiased;overflow-wrap:anywhere}
:where(.k-page,.k-page *,.k-sheet,.k-sheet *){box-sizing:border-box}
:where(.k-page){max-width:760px;margin:0 auto;padding:calc(20px + var(--kami-safe-top,0px)) calc(16px + var(--kami-safe-right,0px)) calc(32px + var(--kami-safe-bottom,0px)) calc(16px + var(--kami-safe-left,0px));display:flex;flex-direction:column;gap:28px}
:where(.k-title){margin:0;font-size:1.625rem;line-height:1.25;font-weight:600;letter-spacing:-.02em}
:where(.k-section){display:flex;flex-direction:column;gap:10px;min-width:0}
:where(.k-section>h2){margin:0;font-size:1.0625rem;font-weight:600}
:where(.k-list){margin:0;padding:0;list-style:none;border:1px solid var(--kami-line);border-radius:14px;overflow:hidden;background:var(--kami-canvas)}
:where(.k-list>li+li){border-top:1px solid var(--kami-line)}
:where(.k-row){display:flex;align-items:center;gap:12px;width:100%;min-height:56px;padding:10px 14px;text-align:left;font:inherit;color:inherit;background:none;border:0}
:where(button.k-row){cursor:pointer}
:where(button.k-row:hover){background:var(--kami-surface)}
:where(button.k-row:active){background:var(--kami-raised)}
:where(.k-row-text){flex:1;min-width:0}
:where(.k-row-text>span){display:block}
:where(.k-muted,.k-row-text>span+span,.k-field>small){color:var(--kami-muted);font-size:.875rem}
:where(.k-button){min-height:44px;padding:9px 18px;border:0;border-radius:11px;font:inherit;font-weight:550;color:var(--kami-ink);background:var(--kami-raised);cursor:pointer}
:where(.k-button:active){opacity:.8}
:where(.k-button:disabled,.k-row:disabled){opacity:.45;cursor:default}
:where(.k-button[data-kind=main]){color:var(--kami-button-text);background:var(--kami-button)}
:where(.k-button[data-kind=danger]){color:var(--kami-danger);background:var(--kami-danger-soft)}
:where(.k-buttons){display:flex;flex-wrap:wrap;gap:10px}
:where(.k-field){display:flex;flex-direction:column;gap:6px;min-width:0}
:where(.k-field>span){font-size:.875rem;font-weight:550}
:where(.k-field>input,.k-field>textarea,.k-field>select){width:100%;min-height:46px;padding:10px 12px;border:1px solid var(--kami-line);border-radius:11px;font:inherit;font-size:max(16px,1rem);color:var(--kami-ink);background:var(--kami-canvas)}
:where(.k-field>textarea){min-height:96px;resize:vertical}
:where(.k-field>[aria-invalid=true]){border-color:var(--kami-danger)}
:where(.k-field>.k-field-error){color:var(--kami-danger)}
:where(.k-toggle){position:relative;flex:none;width:46px;height:28px;margin:0;border:0;border-radius:14px;appearance:none;-webkit-appearance:none;background:var(--kami-muted);cursor:pointer;transition:background .15s}
:where(.k-toggle)::before{content:'';position:absolute;top:3px;left:3px;width:22px;height:22px;border-radius:50%;background:#fff;transition:transform .15s}
:where(.k-toggle:checked){background:var(--kami-accent)}
:where(.k-toggle:checked)::before{transform:translateX(18px)}
:where(.k-tabs){display:flex;gap:4px;padding:4px;border-radius:13px;background:var(--kami-raised);overflow-x:auto}
:where(.k-tabs>button){flex:1;min-height:40px;padding:6px 14px;border:0;border-radius:10px;font:inherit;font-size:.9375rem;color:var(--kami-muted);background:none;white-space:nowrap;cursor:pointer}
:where(.k-tabs>button[aria-selected=true]){color:var(--kami-ink);background:var(--kami-canvas);font-weight:550}
:where(.k-stats){display:grid;grid-template-columns:repeat(auto-fit,minmax(min(140px,100%),1fr));gap:10px}
:where(.k-stat){display:flex;flex-direction:column;gap:2px;padding:14px;border-radius:14px;background:var(--kami-surface)}
:where(.k-stat>strong){font-size:1.5rem;line-height:1.25;font-weight:600}
:where(.k-empty){display:flex;flex-direction:column;align-items:center;gap:8px;padding:40px 20px;text-align:center}
:where(.k-empty>strong){font-weight:600}
:where(.k-problem){display:flex;flex-wrap:wrap;align-items:center;gap:12px;padding:12px 14px;border-radius:12px;color:var(--kami-danger);background:var(--kami-danger-soft)}
:where(.k-sheet){width:min(480px,100%);max-width:100%;max-height:min(85%,720px);margin:auto auto 0;padding:20px 18px calc(20px + var(--kami-safe-bottom,0px));border:0;border-radius:20px 20px 0 0;color:var(--kami-ink);background:var(--kami-canvas);overflow:auto}
:where(.k-sheet)::backdrop{background:rgb(0 0 0/.35)}
:where(.k-sheet>header){display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:14px}
:where(.k-sheet h2){margin:0;font-size:1.125rem;font-weight:600}
@media (min-width:600px){:where(.k-sheet){margin:auto;border-radius:20px}}
:where(.k-chart){position:relative;margin:0;min-width:0}
:where(.k-chart svg){display:block;width:100%;outline:0}
:where(.k-chart text){fill:var(--kami-muted);font-size:12px}
:where(.k-chart-grid){stroke:var(--kami-line);stroke-width:1}
:where(.k-legend){display:flex;flex-wrap:wrap;gap:4px 16px;margin-bottom:8px;font-size:.875rem;color:var(--kami-ink)}
:where(.k-key){display:inline-block;width:14px;height:3px;margin-right:6px;border-radius:2px;vertical-align:middle}
:where(.k-tip){position:absolute;top:0;padding:8px 10px;border:1px solid var(--kami-line);border-radius:9px;font-size:.8125rem;color:var(--kami-ink);background:var(--kami-canvas);box-shadow:0 4px 16px rgb(0 0 0/.12);pointer-events:none;max-width:60%}
:where(.k-hidden){position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}
:where(.k-page,.k-sheet) :where(button,input,select,textarea,svg):focus-visible{outline:2px solid var(--kami-accent);outline-offset:2px}
@media (prefers-reduced-motion:reduce){:where(.k-toggle),:where(.k-toggle)::before{transition:none}}
`
if (typeof document !== 'undefined' && !document.getElementById('kami-ui')) {
  const style = document.createElement('style')
  style.id = 'kami-ui'
  style.textContent = css
  // Before the app's own styles, whatever order the bundler loads them in.
  document.head.prepend(style)
}
