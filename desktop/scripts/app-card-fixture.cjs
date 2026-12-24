const { startFixture } = require('./controller-fixture.cjs')
startFixture({ appBackend: process.env.APPS_BACKEND, appCard: process.env.APPS_ID }).then(fixture => {
  console.log(fixture.origin)
  process.on('message', message => {
    if (message.type === 'stats') process.send({ type: 'stats', records: fixture.records, activeStreams: fixture.activeStreamCount })
    if (message.type === 'show') {
      fixture.durable('assistant/message', { turn: 2, step: 1, message: { id: 'live-show', blocks: [{ id: 'new-show', type: 'tool', name: 'show_app', callId: 'new-show' }] } })
      fixture.durable('tool/result', { callId: 'new-show', status: 'succeeded', app: { id: process.env.APPS_ID } })
    }
  })
  for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, async () => { await fixture.close(); process.exit(0) })
})
