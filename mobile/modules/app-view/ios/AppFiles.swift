import Foundation

/// The files of one app. Everything asked for here comes from the page, so a path is
/// treated as hostile: nothing outside the folder can be opened, whatever it says.
final class AppFiles {
  struct File {
    let handle: FileHandle
    let size: Int64
    let type: String
  }

  private let root: Int32

  init?(folder: String) {
    root = Darwin.open(folder, O_RDONLY | O_DIRECTORY | O_CLOEXEC)
    if root < 0 { return nil }
  }
  deinit { close(root) }

  /// Opens the file for a path as it stands in the address, still percent-encoded.
  /// Each folder is opened from the one before it without following links, so neither
  /// a link in the build nor one swapped in while we look can lead outside.
  func open(_ encodedPath: String) -> File? {
    guard let parts = AppFiles.parts(encodedPath), let name = parts.last else { return nil }
    var folder = dup(root)
    defer { close(folder) }
    for part in parts.dropLast() {
      let next = openat(folder, part, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
      if next < 0 { return nil }
      close(folder)
      folder = next
    }
    // O_NONBLOCK: a named pipe must not hang the app before we see what it is.
    let file = openat(folder, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
    if file < 0 { return nil }
    var info = stat()
    guard fstat(file, &info) == 0, info.st_mode & S_IFMT == S_IFREG else { close(file); return nil }
    return File(handle: FileHandle(fileDescriptor: file, closeOnDealloc: true), size: Int64(info.st_size), type: AppFiles.type(of: name))
  }

  /// The names in a path, decoded once. Nil if any of them could mean something else
  /// to the file system than it did in the address.
  static func parts(_ encodedPath: String) -> [String]? {
    guard encodedPath.isEmpty || encodedPath.hasPrefix("/") else { return nil }
    var parts = encodedPath.split(separator: "/", omittingEmptySubsequences: false).dropFirst().map(String.init)
    if parts.isEmpty { parts = [""] }
    if parts.last == "" { parts[parts.count - 1] = "index.html" }
    var names: [String] = []
    for part in parts {
      guard let name = part.removingPercentEncoding, !name.isEmpty, name != ".", name != "..",
            !name.contains(where: { $0 == "/" || $0 == "\\" || $0 == "\0" }) else { return nil }
      names.append(name)
    }
    return names
  }

  enum Range: Equatable {
    case whole
    case part(from: Int64, to: Int64)
    case impossible
  }

  /// Reads a Range header. Video players ask for one range; several at once get the whole file.
  static func range(_ header: String?, size: Int64) -> Range {
    guard let header, header.lowercased().hasPrefix("bytes=") else { return .whole }
    let ends = header.dropFirst(6).split(separator: "-", omittingEmptySubsequences: false)
      .map { $0.trimmingCharacters(in: .whitespaces) }
    guard ends.count == 2, ends.allSatisfy({ $0.allSatisfy { ("0"..."9").contains($0) } }) else { return .whole }
    if ends[0].isEmpty {
      guard let last = Int64(ends[1]) else { return .whole }
      return last == 0 || size == 0 ? .impossible : .part(from: max(0, size - last), to: size - 1)
    }
    guard let from = Int64(ends[0]), ends[1].isEmpty || Int64(ends[1]) != nil else { return .whole }
    let to = Int64(ends[1]) ?? size - 1
    if !ends[1].isEmpty && to < from { return .whole }
    return from >= size ? .impossible : .part(from: from, to: min(to, size - 1))
  }

  /// Kept the same as in AppFiles.kt. A module script or a WebAssembly file with the wrong type does not run.
  static func type(of name: String) -> String {
    let types = [
      "html": "text/html; charset=utf-8", "htm": "text/html; charset=utf-8",
      "js": "text/javascript; charset=utf-8", "mjs": "text/javascript; charset=utf-8", "css": "text/css; charset=utf-8",
      "json": "application/json", "map": "application/json", "webmanifest": "application/manifest+json",
      "wasm": "application/wasm", "txt": "text/plain; charset=utf-8", "md": "text/markdown; charset=utf-8",
      "csv": "text/csv; charset=utf-8", "xml": "application/xml", "vtt": "text/vtt; charset=utf-8", "pdf": "application/pdf",
      "svg": "image/svg+xml", "png": "image/png", "jpg": "image/jpeg", "jpeg": "image/jpeg", "gif": "image/gif",
      "webp": "image/webp", "avif": "image/avif", "ico": "image/x-icon", "bmp": "image/bmp",
      "woff": "font/woff", "woff2": "font/woff2", "ttf": "font/ttf", "otf": "font/otf",
      "mp4": "video/mp4", "m4v": "video/mp4", "mov": "video/quicktime", "webm": "video/webm", "ogv": "video/ogg",
      "mp3": "audio/mpeg", "m4a": "audio/mp4", "aac": "audio/aac", "wav": "audio/wav", "ogg": "audio/ogg",
      "oga": "audio/ogg", "opus": "audio/ogg", "flac": "audio/flac",
      "glb": "model/gltf-binary", "gltf": "model/gltf+json",
    ]
    let ending = name.split(separator: ".", omittingEmptySubsequences: false).dropFirst().last.map { $0.lowercased() } ?? ""
    return types[ending] ?? "application/octet-stream"
  }
}
