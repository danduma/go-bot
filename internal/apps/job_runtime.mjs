// Runs before a job's own script and gives it `kami`, the parts of the page's SDK that
// make sense without a page, and Kami's tools. The Host knows the app by the session.
import { request } from 'node:http'
import { randomUUID } from 'node:crypto'
import { isDeepStrictEqual } from 'node:util'

const { KAMI_SOCKET: socketPath, KAMI_SESSION: session } = process.env

// The Host keeps only the end of the error output, for the report of a failure.
process.stdout.write = process.stderr.write.bind(process.stderr)

const call = (method, path, body) => new Promise((resolve, reject) => {
  const data = body === undefined ? '' : JSON.stringify(body)
  const sent = request({
    socketPath, method, path, agent: false,
    headers: { 'X-Kami-Session': session, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(data) },
  }, response => {
    const parts = []
    response.on('data', part => parts.push(part))
    response.on('error', reject)
    response.on('end', () => {
      const text = Buffer.concat(parts).toString()
      let value
      try { value = JSON.parse(text) } catch { value = undefined }
      if (response.statusCode < 400) return resolve(value)
      const code = value?.error ?? text.trim()
      reject(Object.assign(new Error(`${method} ${path}: ${code}`), { code, status: response.statusCode }))
    })
  })
  sent.on('error', reject)
  sent.end(data)
})

const part = encodeURIComponent
const read = (collection, id) => call('GET', `/app/records/${part(collection)}/${part(id)}`)

// Every saved change stays in the app's history. A job that finds the same as last time
// must not fill it, so a change that changes nothing is not sent.
async function unchanged(change) {
  if (change.operation === 'delete' || change.id === undefined) return
  try {
    const record = await read(change.collection, change.id)
    if (Object.entries(change.value).every(([name, value]) => isDeepStrictEqual(record.value[name], value))) return record
  } catch (error) {
    if (error.status !== 404) throw error
  }
}

// One after the other, also when the script does not wait: whether a change changes
// anything depends on those before it.
let last = Promise.resolve()
function write(changes) {
  const copy = JSON.parse(JSON.stringify(changes))
  const saved = last.then(() => save(copy))
  last = saved.catch(() => {})
  return saved
}

async function save(changes) {
  const results = [], send = [], touched = new Set()
  for (const given of changes) {
    // A deleted record never returns, so its deletion can always have the same ID. A job
    // that repeats a large deletion then finds the approval it already asked for.
    const changeId = given.changeId ?? (given.operation === 'delete' ? `delete:${given.collection}:${given.id}` : randomUUID())
    const name = JSON.stringify([given.collection, given.id])
    const same = touched.has(name) ? undefined : await unchanged(given)
    if (!same) {
      send.push(results.length)
      touched.add(name)
    }
    results.push(same ?? { ...given, changeId })
  }
  if (!send.length) return results
  const saved = await call('POST', '/app/records', { changes: send.map(at => results[at]) })
  if (saved.pending) return { pending: true, approval: saved.approval }
  send.forEach((at, n) => { results[at] = saved.results[n].record })
  return results
}

const one = async change => {
  const saved = await write([change])
  return saved.pending ? saved : saved[0]
}

const records = {
  write,
  collections: async () => (await call('GET', '/app/records/collections')).collections,
  collection: collection => ({
    put: (value, id = randomUUID()) => one({ operation: 'put', collection, id, value }),
    patch: (id, value) => one({ operation: 'patch', collection, id, value }),
    delete: id => one({ operation: 'delete', collection, id }),
    get: id => read(collection, id),
    list: async ({ where, ...options } = {}) => {
      const query = new URLSearchParams({ collection })
      if (where) query.set('where', JSON.stringify(where))
      for (const [name, value] of Object.entries(options)) if (value !== undefined) query.set(name, value)
      return (await call('GET', `/app/records?${query}`)).records
    },
  }),
}

globalThis.kami = {
  newId: randomUUID,
  records,
  db: records,
  async fetch(input, { key, ...init } = {}) {
    const wanted = new Request(input, init), headers = {}
    wanted.headers.forEach((value, name) => { headers[name] = [value] })
    const body = wanted.body ? Buffer.from(await wanted.arrayBuffer()).toString('base64') : undefined
    const answer = await call('POST', '/app/fetch', { url: wanted.url, method: wanted.method, headers, body, key })
    if (answer.pending) return { pending: true, approval: answer.approval }
    const empty = wanted.method === 'HEAD' || [101, 204, 205, 304].includes(answer.status)
    const response = new Response(empty ? null : Buffer.from(answer.body ?? '', 'base64'), {
      status: answer.status,
      headers: Object.entries(answer.headers ?? {}).flatMap(([name, values]) => values.map(value => [name, value])),
    })
    Object.defineProperty(response, 'url', { value: answer.url })
    return response
  },
  ask: async (prompt, schema) => (await call('POST', '/app/ask', { prompt, schema })).value,
  /** The live line under the app's icon in Kami. */
  tile: { set: async text => { await call('PUT', '/app/tile', { text: String(text ?? '') }) } },
  tools: {
    list: () => call('GET', '/tools'),
    /** Gives the tool's text, which is JSON for many tools. */
    async call(name, args = {}) {
      const result = await call('POST', '/tools/call', { name, arguments: args })
      if (result.isError) throw new Error(`${name}: ${result.text}`)
      return result.text
    },
  },
}
