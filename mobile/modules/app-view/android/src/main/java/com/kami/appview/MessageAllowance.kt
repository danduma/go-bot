package com.kami.appview

/**
 * How much one page may send. It refills with time. A message above it is refused, and the page can send it
 * again a little later, so an honest app that saves a lot only waits. A page that goes on and on is a flood:
 * everything a page sends lies in Kami's own memory until it has been handled.
 * Kept the same as in MessageAllowance.swift.
 *
 * [last] is in seconds, from a clock that is never set back.
 */
class MessageAllowance(private var last: Double) {
  enum class Answer { YES, LATER, FLOOD }

  private var messages = MESSAGES
  private var characters = CHARACTERS
  private var refusals = REFUSALS

  fun take(length: Int, now: Double): Answer {
    val passed = now - last
    last = now
    messages = minOf(MESSAGES, messages + passed * MESSAGES_PER_SECOND)
    characters = minOf(CHARACTERS, characters + passed * CHARACTERS_PER_SECOND)
    refusals = minOf(REFUSALS, refusals + passed * REFUSALS_PER_SECOND)
    if (messages >= 1 && characters >= length) {
      messages -= 1
      characters -= length
      return Answer.YES
    }
    if (refusals < 1) return Answer.FLOOD
    refusals -= 1
    return Answer.LATER
  }

  private companion object {
    const val MESSAGES = 20_000.0
    const val MESSAGES_PER_SECOND = 1_000.0
    const val CHARACTERS = 32.0 * 1024 * 1024
    const val CHARACTERS_PER_SECOND = 8.0 * 1024 * 1024
    // More than one try with every frame, which is as often as an app has any reason to ask.
    const val REFUSALS = 50_000.0
    const val REFUSALS_PER_SECOND = 100.0
  }
}
