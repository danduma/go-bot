package com.kami.voice

import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition

class VoiceCaptureModule : Module() {
  @Volatile private var running = false
  private var recorder: AudioRecord? = null
  private var worker: Thread? = null
  override fun definition() = ModuleDefinition {
    Name("KamiVoiceCapture")
    Events("samples", "problem")
    AsyncFunction("start") { start() }
    AsyncFunction("stop") { stop() }
    OnActivityEntersBackground {
      if (running) { stop(); sendEvent("problem", mapOf("message" to "audio-capture")) }
    }
    OnDestroy { stop() }
  }
  @Synchronized private fun start() {
    if (running) return
    val minimum = AudioRecord.getMinBufferSize(16000, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
    val audio = AudioRecord(MediaRecorder.AudioSource.VOICE_RECOGNITION, 16000,
      AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, maxOf(minimum, 8192))
    if (audio.state != AudioRecord.STATE_INITIALIZED) { audio.release(); error("audio-capture") }
    try { audio.startRecording() } catch (e: Exception) { audio.release(); throw e }
    recorder = audio
    running = true
    worker = Thread({
      val buffer = ShortArray(4096)
      try {
        while (running) {
          val count = audio.read(buffer, 0, buffer.size)
          if (!running) break
          if (count < 0) error("audio-capture")
          if (count > 0) sendEvent("samples", mapOf("samples" to (0 until count).map { buffer[it].toDouble() / 32768.0 }, "sampleRate" to 16000))
        }
      } catch (_: Exception) {
        if (running) sendEvent("problem", mapOf("message" to "audio-capture"))
      } finally { running = false; audio.release() }
    }, "kami-voice").also { it.start() }
  }
  @Synchronized private fun stop() {
    running = false
    try { recorder?.stop() } catch (_: IllegalStateException) {}
    worker?.join()
    worker = null; recorder = null
  }
}
