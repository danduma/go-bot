package com.kami.appview

/**
 * How much one page may send. It refills with time, so a busy app is fine and a flood is not:
 * everything a page sends lies in Kami's own memory until it has been handled.
 * Kept the same as in MessageAllowance.swift.
 *
 * [last] is in seconds, from a clock that is never set back. [most] is how many messages may come at once.
 */
class MessageAllowance(private var last: Double, private val most: Double = MESSAGES) {
  private var messages = most
  private var characters = CHARACTERS

  /** False once the page has sent more than it may. */
  fun take(length: Int, now: Double): Boolean {
    messages = minOf(most, messages + (now - last) * MESSAGES_PER_SECOND) - 1
    characters = minOf(CHARACTERS, characters + (now - last) * CHARACTERS_PER_SECOND) - length
    last = now
    return messages >= 0 && characters >= 0
  }

  private companion object {
    const val MESSAGES = 10_000.0
    const val MESSAGES_PER_SECOND = 1_000.0
    const val CHARACTERS = 32.0 * 1024 * 1024
    const val CHARACTERS_PER_SECOND = 8.0 * 1024 * 1024
  }
}
