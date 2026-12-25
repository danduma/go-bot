import Foundation

/// How much one page may send. It refills with time, so a busy app is fine and a flood is not:
/// everything a page sends lies in Kami's own memory until it has been handled.
/// Kept the same as in MessageAllowance.kt.
struct MessageAllowance {
  static let messages = 10_000.0, messagesPerSecond = 1_000.0
  static let characters = 32.0 * 1024 * 1024, charactersPerSecond = 8.0 * 1024 * 1024
  private var messages = MessageAllowance.messages, characters = MessageAllowance.characters
  private var last: TimeInterval

  /// `now` is in seconds, from a clock that is never set back.
  init(now: TimeInterval) { last = now }

  /// False once the page has sent more than it may.
  mutating func take(_ length: Int, now: TimeInterval) -> Bool {
    messages = min(MessageAllowance.messages, messages + (now - last) * MessageAllowance.messagesPerSecond) - 1
    characters = min(MessageAllowance.characters, characters + (now - last) * MessageAllowance.charactersPerSecond) - Double(length)
    last = now
    return messages >= 0 && characters >= 0
  }
}
