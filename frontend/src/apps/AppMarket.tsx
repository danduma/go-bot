import { useEffect, useRef, useState } from 'react'
import { ArrowLeft, Check, Download, ExternalLink, Layers2, LoaderCircle, RefreshCw, Search } from 'lucide-react'
import type { AppRequest } from './bridge'
import { updateAvailable, installLabel, marketAssetPath, marketMatches, marketText, packageSize, type MarketEntry } from './market'
import { useAppMarket } from './useAppMarket'
import './market.css'

export function AppMarket({ request, userId, language, t, onInstalled }: { request: AppRequest; userId: string; language: string; t: (text: string) => string; onInstalled: () => void }) {
  const market = useAppMarket(request, language), [query, setQuery] = useState(''), [selected, setSelected] = useState<string>()
  const heading = useRef<HTMLHeadingElement>(null), lastTrigger = useRef<HTMLButtonElement | null>(null)
  const knownInstallations = useRef(new Set<string>())
  useEffect(() => {
    const ids = Object.entries(market.view?.installations ?? {}).map(([id, row]) => id + '/' + row.packageId)
    const changed = ids.some(id => !knownInstallations.current.has(id))
    knownInstallations.current = new Set(ids)
    if (changed) onInstalled()
  }, [market.view, onInstalled])
  const entry = market.view?.catalog.find(row => row.id === selected)
  const asset = (e: MarketEntry, name: string) => marketAssetPath(e.id, name) + '?userId=' + encodeURIComponent(userId)
  useEffect(() => { if (selected) heading.current?.focus(); else lastTrigger.current?.focus() }, [selected])
  const action = (e: MarketEntry) => {
    const installation = market.view?.installations[e.id], update = updateAvailable(e, installation), installed = !!installation && !update, op = market.view?.operations[e.id]
    const busy = market.submitting === e.id || !!op && op.state !== 'failed'
    const percent = op?.total ? Math.min(100, Math.round(op.received * 100 / op.total)) : undefined
    return <div className="app-market-install">
      <button type="button" className={'app-market-button' + (installed ? ' is-installed' : '')} disabled={installed || busy || !!market.submitting} onClick={() => void (update ? market.update(e.id) : market.install(e.id))}>
        {installed ? <Check size={16} /> : busy ? <LoaderCircle size={16} className="app-market-spinner" /> : update ? <RefreshCw size={16} /> : <Download size={16} />}
        {t(busy && !op ? 'Installing…' : installLabel(!!installation, op, update))}{op?.state === 'downloading' && percent !== undefined && <span>{percent}%</span>}
      </button>
      {op?.state === 'failed' && !installed && <p className="app-market-error" role="alert">{t(op.error || (update ? 'App update failed. Please retry.' : 'App installation failed. Please retry.'))}</p>}
    </div>
  }
  return <section className="app-market" aria-label={t('App market')}>
    <header className="app-market-heading">
      <div>{entry && <button type="button" className="app-market-back" onClick={() => setSelected(undefined)}><ArrowLeft size={17} />{t('App market')}</button>}
        <h1 ref={heading} tabIndex={-1}>{entry ? marketText(entry.name, language) : t('App market')}</h1>
        <p>{entry ? marketText(entry.summary, language) : t('Find an app. Make it yours.')}</p>
      </div>
      <button type="button" className="icon-button" aria-label={t('Reload')} onClick={() => void market.refresh()}><RefreshCw size={17} /></button>
    </header>
    {(market.error || market.view?.catalogError) && <div className="app-market-feedback" role="alert"><p>{t(market.error || 'The app catalog is temporarily unavailable. Your installed apps are still available.')}</p><button type="button" onClick={() => void market.refresh()}>{t('Retry')}</button></div>}
    {market.loading && !market.view && <p className="apps-state-note" role="status">{t('Loading…')}</p>}
    {entry ? <div className="app-market-detail">
      {entry.screenshots[0] && <img className="app-market-hero" src={asset(entry, entry.screenshots[0])} alt={marketText(entry.name, language)} />}
      <div className="app-market-detail-body"><div className="app-market-description">{marketText(entry.description, language).split('\n').filter(Boolean).map((p, i) => <p key={i}>{p}</p>)}</div>{action(entry)}</div>
      {entry.screenshots.length > 1 && <div className="app-market-screenshots">{entry.screenshots.slice(1).map(name => <img key={name} src={asset(entry, name)} alt={marketText(entry.name, language)} loading="lazy" />)}</div>}
      <dl className="app-market-facts"><div><dt>{t('Maintainer')}</dt><dd>{entry.maintainer}</dd></div><div><dt>{t('Download size')}</dt><dd>{packageSize(entry.size)}</dd></div><div><dt>{t('License')}</dt><dd>{entry.license}</dd></div><div><dt>{t('Source')}</dt><dd><a href={entry.sourceUrl} target="_blank" rel="noreferrer">GitHub <ExternalLink size={13} /></a></dd></div></dl>
    </div> : <>
      <div className="app-market-filters"><label className="app-market-search"><Search size={17} /><input aria-label={t('Search the app market')} placeholder={t('Search the app market')} value={query} onChange={e => setQuery(e.target.value)} /></label></div>
      <div className="app-market-grid">{market.view?.catalog.filter(e => marketMatches(e, query, language)).map(e => <article className="app-market-card" key={e.id}>
        <button type="button" className="app-market-card-main" onClick={event => { lastTrigger.current = event.currentTarget; setSelected(e.id) }}>
          {e.screenshots[0] ? <img src={asset(e, e.screenshots[0])} alt="" loading="lazy" /> : <div className="app-market-card-mark"><Layers2 size={36} strokeWidth={1.4} /></div>}
          <div className="app-market-card-copy"><h2>{marketText(e.name, language)}</h2><p>{marketText(e.summary, language)}</p></div>
        </button>
        <div className="app-market-card-footer"><small>{packageSize(e.size)}</small>{action(e)}</div>
      </article>)}</div>
      {market.view && !market.view.catalogError && !market.view.catalog.filter(e => marketMatches(e, query, language)).length && <p className="app-market-empty">{t(market.view.catalog.length ? 'No matching apps.' : 'More apps are on the way.')}</p>}
    </>}
  </section>
}
