export const speechSources = { device: 'Device recognition', local: 'Local whisper.cpp', outside: 'OpenAI transcription' } as const
export const speechDestinations = {
  device: 'Audio goes to your device recogniser. Its privacy settings apply.',
  local: 'Audio goes to whisper.cpp on the computer that runs your Host. It is not sent to an outside service.',
  outside: 'Audio goes through the Host to OpenAI. Your key stays on the Host.',
} as const

export type SpeechSettings = { source: 'device' | 'local' | 'outside'; localUrl: string; hasApiKey: boolean; apiKey?: string }
export type SpeechUpdate = { text: string; final: boolean; error?: string }
export const speechPath = '/v1/speech'
export const voiceProblem = 'Voice is not available on this device.'

export function wav(samples: Float32Array, rate: number): ArrayBuffer {
  const data = new ArrayBuffer(44 + samples.length * 2), view = new DataView(data)
  const text = (offset: number, value: string) => { for (let i = 0; i < value.length; i++) view.setUint8(offset + i, value.charCodeAt(i)) }
  text(0, 'RIFF'); view.setUint32(4, data.byteLength - 8, true); text(8, 'WAVE'); text(12, 'fmt ')
  view.setUint32(16, 16, true); view.setUint16(20, 1, true); view.setUint16(22, 1, true)
  view.setUint32(24, rate, true); view.setUint32(28, rate * 2, true); view.setUint16(32, 2, true); view.setUint16(34, 16, true)
  text(36, 'data'); view.setUint32(40, samples.length * 2, true)
  samples.forEach((sample, i) => { const v = Math.max(-1, Math.min(1, sample)); view.setInt16(44 + i * 2, Math.round(v * (v < 0 ? 32768 : 32767)), true) })
  return data
}

/** Recording boundaries depend on samples, never on a pause or a wall clock. */
export class PCMChunks {
  private parts: Float32Array[] = []
  private count = 0
  private rate: number
  private emit: (chunk: ArrayBuffer) => void
  constructor(rate: number, emit: (chunk: ArrayBuffer) => void) { this.rate = rate; this.emit = emit }
  push(samples: Float32Array) {
    let at = 0
    while (at < samples.length) {
      const take = Math.min(samples.length - at, this.rate * 4 - this.count)
      this.parts.push(samples.slice(at, at + take)); this.count += take; at += take
      if (this.count === this.rate * 4) this.flush()
    }
  }
  flush() {
    if (!this.count) return
    const input = new Float32Array(this.count)
    let at = 0; for (const part of this.parts) { input.set(part, at); at += part.length }
    // whisper.cpp accepts 16 kHz PCM. Both providers receive the same recording.
    const output = new Float32Array(Math.max(1, Math.round(input.length * 16000 / this.rate)))
    for (let i = 0; i < output.length; i++) {
      const from = i * this.rate / 16000, left = Math.floor(from), fraction = from - left
      output[i] = input[left] * (1 - fraction) + input[Math.min(left + 1, input.length - 1)] * fraction
    }
    this.parts = []; this.count = 0
    this.emit(wav(output, 16000))
  }
}

// Chinese and Japanese characters and their punctuation. Korean puts spaces between words.
const unspaced = '[\\u2e80-\\u312f\\u31f0-\\u31ff\\u3400-\\u9fff\\uf900-\\ufaff\\uff01-\\uff9f\\u{20000}-\\u{3ffff}]'
const endsUnspaced = new RegExp(unspaced + '$', 'u'), startsUnspaced = new RegExp('^' + unspaced, 'u')
/** Join separately recognised pieces the way their language writes them. */
export function joinSpeech(before: string, after: string) {
  before = before.trim(); after = after.trim()
  if (!before || !after) return before || after
  return before + (endsUnspaced.test(before) || startsUnspaced.test(after) ? '' : ' ') + after
}

export class DictationStream {
  private pending = Promise.resolve()
  private cancelled = false
  private finished = false
  private failure: unknown
  private text = ''
  private send: (chunk: ArrayBuffer, emit: (update: SpeechUpdate) => void) => Promise<void>
  private onText: (text: string) => void
  constructor(send: (chunk: ArrayBuffer, emit: (update: SpeechUpdate) => void) => Promise<void>, onText: (text: string) => void) { this.send = send; this.onText = onText }
  push(chunk: ArrayBuffer) {
    if (this.finished || this.cancelled) return
    this.pending = this.pending.then(async () => {
      if (this.cancelled || this.failure) return
      let current = ''
      await this.send(chunk, update => {
        if (this.cancelled) return
        if (update.error) throw new Error(update.error)
        current = update.text
        this.onText(joinSpeech(this.text, current))
      })
      if (!this.cancelled) this.text = joinSpeech(this.text, current)
    }).catch(error => { this.failure = error })
  }
  async check() { await this.pending; if (this.failure && !this.cancelled) throw this.failure }
  async stop() { this.finished = true; await this.pending; if (this.failure && !this.cancelled) throw this.failure }
  cancel() { this.cancelled = true }
}

export class DeviceTranscript {
  private final = ''
  private interim = ''
  endPhrase() { this.final = joinSpeech(this.final, this.interim); this.interim = '' }
  update(text: string, final: boolean) {
    const result = joinSpeech(this.final, text)
    this.interim = final ? '' : text
    if (final) this.final = result
    return result
  }
}

/** Read updates as the Host flushes them, including the last line without a newline. */
export async function readSpeech(response: Response, emit: (update: SpeechUpdate) => void) {
  if (!response.ok || !response.body) throw new Error(voiceProblem)
  const reader = response.body.getReader(), decoder = new TextDecoder()
  let buffered = '', final = false
  const line = (text: string) => {
    if (!text.trim()) return
    const update = JSON.parse(text) as SpeechUpdate
    if (update.error) throw new Error(update.error)
    final ||= update.final
    emit(update)
  }
  try {
    while (true) {
      const next = await reader.read()
      buffered += decoder.decode(next.value, { stream: !next.done })
      let end: number
      while ((end = buffered.indexOf('\n')) >= 0) { line(buffered.slice(0, end)); buffered = buffered.slice(end + 1) }
      if (next.done) break
    }
    line(buffered)
    if (!final) throw new Error('speech_stream_interrupted')
  } finally { await reader.cancel().catch(() => {}); reader.releaseLock() }
}
