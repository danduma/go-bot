package com.kami.appview

/** Who an app is to the web view, and which addresses it may reach. */
class AppAddress private constructor(val id: String, private val allowed: List<String>) {
  // One name under ".invalid", which never exists on the internet. Each app is a site of its
  // own: under a shared parent such as "apps.kami.invalid" they could pass each other cookies.
  val origin = "https://app-$id.invalid"
  val home = "$origin/"

  val reachesOutside = allowed.isNotEmpty()

  /** True for the app's own files. */
  fun owns(url: String) = url.startsWith(home)

  /** True for an address the app may get data from. */
  fun allows(url: String) = allowed.any { url.startsWith("$it/") }

  /**
   * Sent with every file, so that workers are held to it as well. Kept the same as in AppAddress.swift.
   * Allowed addresses give data, pictures and sound, never code: what runs is what was published.
   */
  val policy: String = listOf(
    "default-src 'self' data: blob:" + allowed.joinToString("") { " $it" },
    "script-src 'self' 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:",
    "style-src 'self' 'unsafe-inline' data: blob:",
    "worker-src 'self' data: blob:",
    "frame-src 'none'", "object-src 'none'", "form-action 'self'", "base-uri 'self'",
  ).joinToString("; ")

  companion object {
    private val name = Regex("[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}")
    private val outside = Regex("(https|wss)://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?")

    /** Null if the ID or an address could be read as something else inside an address or a policy. */
    fun of(id: String, allowed: List<String>): AppAddress? =
      // The all-zero ID is refused because WebKit cannot keep data for it.
      if (name.matches(id) && id.any { it != '0' && it != '-' } && allowed.all { outside.matches(it) }) AppAddress(id, allowed) else null
  }
}
