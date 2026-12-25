import Foundation

/// How much one page may send. It refills with time. A message above it is refused, and the page can send it
/// again a little later, so an honest app that saves a lot only waits. A page that goes on and on is a flood:
/// everything a page sends lies in Kami's own memory until it has been handled.
/// Kept the same as in MessageAllowance.kt.
struct MessageAllowance {
  enum Answer { case yes, later, flood }

  static let messages = 20_000.0, messagesPerSecond = 1_000.0
  static let characters = 32.0 * 1024 * 1024, charactersPerSecond = 8.0 * 1024 * 1024
  /// More than one try with every frame, which is as often as an app has any reason to ask.
  static let refusals = 50_000.0, refusalsPerSecond = 100.0
  private let times: Double
  private var messages: Double, characters: Double, refusals: Double
  private var last: TimeInterval

  /// `now` is in seconds, from a clock that is never set back. `times` makes everything larger.
  init(now: TimeInterval, times: Double = 1) {
    self.times = times
    last = now
    messages = MessageAllowance.messages * times
    characters = MessageAllowance.characters * times
    refusals = MessageAllowance.refusals * times
  }

  mutating func take(_ length: Int, now: TimeInterval) -> Answer {
    let passed = (now - last) * times
    last = now
    messages = min(MessageAllowance.messages * times, messages + passed * MessageAllowance.messagesPerSecond)
    characters = min(MessageAllowance.characters * times, characters + passed * MessageAllowance.charactersPerSecond)
    refusals = min(MessageAllowance.refusals * times, refusals + passed * MessageAllowance.refusalsPerSecond)
    if messages >= 1 && characters >= Double(length) {
      messages -= 1
      characters -= Double(length)
      return .yes
    }
    if refusals < 1 { return .flood }
    refusals -= 1
    return .later
  }
}
