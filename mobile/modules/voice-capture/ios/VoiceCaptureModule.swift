import AVFoundation
import ExpoModulesCore

public class VoiceCaptureModule: Module {
  private var engine: AVAudioEngine?
  public func definition() -> ModuleDefinition {
    Name("KamiVoiceCapture")
    Events("samples", "problem")
    AsyncFunction("start") { try self.start() }.runOnQueue(.main)
    AsyncFunction("stop") { self.stop() }.runOnQueue(.main)
    OnAppEntersBackground {
      if self.engine != nil {
        self.stop()
        self.sendEvent("problem", ["message": "audio-capture"])
      }
    }
    OnDestroy { self.stop() }
  }
  private func start() throws {
    if engine != nil { return }
    let session = AVAudioSession.sharedInstance()
    // Spoken replies use this session too, and .record would silence them. Same setup as the device recogniser.
    try session.setCategory(.playAndRecord, mode: .measurement, options: [.defaultToSpeaker, .allowBluetooth])
    try session.setActive(true)
    let capture = AVAudioEngine()
    let input = capture.inputNode
    let format = input.outputFormat(forBus: 0)
    guard format.sampleRate > 0, format.channelCount > 0 else {
      try? session.setActive(false)
      throw NSError(domain: "KamiVoiceCapture", code: 1)
    }
    input.installTap(onBus: 0, bufferSize: 4096, format: format) { [weak self] buffer, _ in
      guard let channels = buffer.floatChannelData else { return }
      let count = Int(buffer.frameLength)
      // Mix down on the capture thread; no recording is saved to disk.
      var mono = [Float](repeating: 0, count: count)
      for channel in 0..<Int(buffer.format.channelCount) {
        for i in 0..<count { mono[i] += channels[channel][i] / Float(buffer.format.channelCount) }
      }
      self?.sendEvent("samples", ["samples": mono, "sampleRate": buffer.format.sampleRate])
    }
    do {
      try capture.start()
      engine = capture
    } catch {
      input.removeTap(onBus: 0)
      try? session.setActive(false)
      throw error
    }
  }
  private func stop() {
    guard let capture = engine else { return }
    engine = nil
    capture.stop()
    capture.inputNode.removeTap(onBus: 0)
    try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
  }
}
