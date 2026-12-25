package com.kami.appview

import java.io.FilterInputStream
import java.io.InputStream

/** The first [left] bytes of a stream, as if it ended there. */
class FirstBytes(stream: InputStream, private var left: Long) : FilterInputStream(stream) {
  override fun read(): Int = if (left <= 0) -1 else super.read().also { if (it >= 0) left-- }

  override fun read(bytes: ByteArray, offset: Int, length: Int): Int {
    if (length == 0) return 0
    if (left <= 0) return -1
    return super.read(bytes, offset, minOf(length.toLong(), left).toInt()).also { if (it > 0) left -= it }
  }

  override fun skip(count: Long): Long = super.skip(minOf(count, left)).also { left -= it }
  // WebView takes this as the size when it works out where a range lies.
  override fun available(): Int = minOf(super.available().toLong(), left).toInt()
  override fun markSupported() = false
}

/** The answer to HEAD: no bytes, but the size of the file, from which WebView makes the Content-Length. */
class NoBytes(private val size: Long) : InputStream() {
  override fun read() = -1
  override fun available(): Int = minOf(size, Int.MAX_VALUE.toLong()).toInt()
}
