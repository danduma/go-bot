package com.kami.appview

import java.io.File
import java.io.IOException

/**
 * Remembers which apps are open, in files, because an app can close all of Kami. One that did is not
 * opened again by itself, or Kami might never get past its start. Kept the same as in OpenApps.swift.
 */
class OpenApps(private val folder: File) {
  private val open = mutableListOf<String>()
  private val left: MutableSet<String>

  init {
    folder.mkdirs()
    left = folder.list().orEmpty().toMutableSet()
  }

  /** False if Kami ended while this app was open in front of the person, until [allow]. */
  fun mayOpen(id: String) = id !in left
  fun allow(id: String) { if (left.remove(id)) mark(id, false) }

  fun opened(id: String) { open += id; mark(id, true) }
  fun closed(id: String) {
    open -= id
    if (id !in open) mark(id, false)
  }

  /** The system ends apps in the background all the time. That is no fault of theirs. */
  fun background() = open.forEach { mark(it, false) }
  fun foreground() = open.forEach { mark(it, true) }

  private fun mark(id: String, isOpen: Boolean) {
    // On a full phone the app still opens, only without this.
    try { File(folder, id).run { if (isOpen) createNewFile() else delete() } } catch (_: IOException) {}
  }
}
