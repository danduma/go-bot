import { PCMChunks } from './voiceStream.ts'

/** No speech endpointer: the owner decides when the microphone stops. */
export async function captureVoice(emit: (chunk: ArrayBuffer) => void) {
  const media = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1 }, video: false })
  let context: AudioContext | undefined
  try {
    context = new AudioContext()
    await context.resume()
    const source = context.createMediaStreamSource(media)
    // ScriptProcessor also works in the desktop's custom secure origin. Processing is
    // bounded to copying PCM; provider requests run outside the audio callback.
    const processor = context.createScriptProcessor(4096, 1, 1)
    const chunks = new PCMChunks(context.sampleRate, emit)
    processor.onaudioprocess = event => chunks.push(event.inputBuffer.getChannelData(0))
    source.connect(processor); processor.connect(context.destination)
    let ended = false
    const stop = (flush: boolean) => {
      if (ended) return
      ended = true; processor.onaudioprocess = null
      source.disconnect(); processor.disconnect(); media.getTracks().forEach(track => track.stop())
      void context?.close()
      if (flush) chunks.flush()
    }
    return { stop: () => stop(true), cancel: () => stop(false) }
  } catch (error) { media.getTracks().forEach(track => track.stop()); void context?.close(); throw error }
}
