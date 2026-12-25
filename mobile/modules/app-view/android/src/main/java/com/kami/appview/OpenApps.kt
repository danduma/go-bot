package com.kami.appview

import java.io.File
import java.io.IOException

/**
 * Remembers which apps are in front of the person, in files, because an app can close all of Kami. One that
 * did is not opened again by itself, or Kami might never get past its start. An app that is hidden or paused
 * has no mark, and none has one while Kami is not in front: the system ends Kami there all the time.
 * Kept the same as in OpenApps.swift, except for [isEnding].
 */
class OpenApps(private val folder: File, isInFront: Boolean) {
  private val left: MutableSet<String>
  private val shown = mutableMapOf<Any, String>()
  private var marked = emptySet<String>()

  /** Whether the person is looking at Kami. */
  var isInFront = isInFront
    set(value) { field = value; update() }

  /**
   * Set when an error is about to end Kami. Android then still says that Kami leaves the front and that its views
   * are hidden, and without this the marks would go just when they are needed.
   */
  @Volatile var isEnding = false

  init {
    folder.mkdirs()
    left = folder.list().orEmpty().toMutableSet()
  }

  /** False if Kami ended while this app was in front of the person, until [allow]. */
  fun mayOpen(id: String) = id !in left
  fun allow(id: String) { if (left.remove(id) && id !in marked) mark(id, false) }

  /** The app that runs on the screen in this view. Null for none. */
  fun show(id: String?, view: Any) {
    if (id == null) shown.remove(view) else shown[view] = id
    update()
  }

  private fun update() {
    if (isEnding) return
    val wanted = if (isInFront) shown.values.toSet() else emptySet()
    for (id in marked - wanted) mark(id, false)
    for (id in wanted - marked) mark(id, true)
    marked = wanted
  }

  private fun mark(id: String, isShown: Boolean) {
    // On a full phone the app still opens, only without this.
    try { File(folder, id).run { if (isShown) createNewFile() else delete() } } catch (_: IOException) {}
  }
}
