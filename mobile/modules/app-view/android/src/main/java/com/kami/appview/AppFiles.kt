package com.kami.appview

import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.nio.ByteBuffer
import java.nio.charset.CharacterCodingException

/**
 * The files of one app. Everything asked for here comes from the page, so a path is
 * treated as hostile: nothing outside the folder can be opened, whatever it says.
 */
class AppFiles(folder: File) {
  private val root = folder.canonicalFile

  /** The file for a path as it stands in the address, still percent-encoded. */
  fun find(encodedPath: String): File? {
    val file = File(root, (parts(encodedPath) ?: return null).joinToString("/"))
    // Different only if some part of the path is a link. A build has none, so none is followed, and what
    // is left lies inside the folder. The system throws where a name is longer than it takes.
    return try { if (file.canonicalPath == file.path && file.isFile) file else null } catch (_: IllegalStateException) { null }
  }

  sealed interface Range {
    data object Whole : Range
    data class Part(val from: Long, val to: Long) : Range
    /** Past the end of the file, or not to be understood. Answered with 416. */
    data object Impossible : Range
  }

  companion object {
    /**
     * The names in a path, decoded once. Null if any of them could mean something else
     * to the file system than it did in the address.
     */
    fun parts(encodedPath: String): List<String>? {
      if (encodedPath.isNotEmpty() && !encodedPath.startsWith("/")) return null
      val parts = encodedPath.removePrefix("/").split("/").toMutableList()
      if (parts.last() == "") parts[parts.size - 1] = "index.html"
      return parts.map { part ->
        val name = decode(part) ?: return null
        if (name == "" || name == "." || name == ".." || name.any { it == '/' || it == '\\' || it == '\u0000' }) return null
        name
      }
    }

    /** Strict, unlike Uri.decode, which puts a replacement character where it cannot read. */
    private fun decode(part: String): String? {
      val bytes = ByteArrayOutputStream()
      var at = 0
      while (at < part.length) {
        if (part[at] == '%') {
          val high = Character.digit(part.getOrElse(at + 1) { ' ' }, 16)
          val low = Character.digit(part.getOrElse(at + 2) { ' ' }, 16)
          if (high < 0 || low < 0) return null
          bytes.write(high * 16 + low)
          at += 3
        } else {
          val end = part.indexOf('%', at).let { if (it < 0) part.length else it }
          bytes.write(part.substring(at, end).toByteArray())
          at = end
        }
      }
      return try { Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes.toByteArray())).toString() } catch (_: CharacterCodingException) { null }
    }

    /** Reads a Range header. Video players ask for one range; several at once get the whole file. */
    fun range(header: String?, size: Long): Range {
      if (header == null || !header.startsWith("bytes=", ignoreCase = true) || ',' in header) return Range.Whole
      val ends = header.substring(6).split("-").map { it.trim() }
      if (ends.size != 2 || ends.all { it == "" } || !ends.all { end -> end.all { it in '0'..'9' } }) return Range.Impossible
      // A number too long to read is past the end of any file.
      val from = ends[0].toLongOrNull() ?: Long.MAX_VALUE
      val to = ends[1].toLongOrNull() ?: Long.MAX_VALUE
      if (ends[0] == "") return if (to == 0L || size == 0L) Range.Impossible else Range.Part(maxOf(0, size - to), size - 1)
      return if (from >= size || to < from) Range.Impossible else Range.Part(from, minOf(to, size - 1))
    }

    /** Kept the same as in AppFiles.swift. A module script or a WebAssembly file with the wrong type does not run. */
    fun type(name: String): String = types[name.substringAfterLast('.', "").lowercase()] ?: "application/octet-stream"

    private val types = mapOf(
      "html" to "text/html; charset=utf-8", "htm" to "text/html; charset=utf-8",
      "js" to "text/javascript; charset=utf-8", "mjs" to "text/javascript; charset=utf-8", "css" to "text/css; charset=utf-8",
      "json" to "application/json", "map" to "application/json", "webmanifest" to "application/manifest+json",
      "wasm" to "application/wasm", "txt" to "text/plain; charset=utf-8", "md" to "text/markdown; charset=utf-8",
      "csv" to "text/csv; charset=utf-8", "xml" to "application/xml", "vtt" to "text/vtt; charset=utf-8", "pdf" to "application/pdf",
      "svg" to "image/svg+xml", "png" to "image/png", "jpg" to "image/jpeg", "jpeg" to "image/jpeg", "gif" to "image/gif",
      "webp" to "image/webp", "avif" to "image/avif", "ico" to "image/x-icon", "bmp" to "image/bmp",
      "woff" to "font/woff", "woff2" to "font/woff2", "ttf" to "font/ttf", "otf" to "font/otf",
      "mp4" to "video/mp4", "m4v" to "video/mp4", "mov" to "video/quicktime", "webm" to "video/webm", "ogv" to "video/ogg",
      "mp3" to "audio/mpeg", "m4a" to "audio/mp4", "aac" to "audio/aac", "wav" to "audio/wav", "ogg" to "audio/ogg",
      "oga" to "audio/ogg", "opus" to "audio/ogg", "flac" to "audio/flac",
      "glb" to "model/gltf-binary", "gltf" to "model/gltf+json",
    )
  }
}
