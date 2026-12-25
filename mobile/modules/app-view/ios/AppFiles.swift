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
  private var rootPath = ""

  init?(folder: String) {
    root = Darwin.open(folder, O_RDONLY | O_DIRECTORY | O_CLOEXEC)
    if root < 0 { return nil }
    rootPath = AppFiles.path(of: root)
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
    // A second lock behind the check of the names. It asks about the folder and not the file, because a
    // file that several builds share through hard links has several paths.
    let place = AppFiles.path(of: folder)
    guard !rootPath.isEmpty, (place + "/").utf8.starts(with: (rootPath + "/").utf8) else { return nil }
    // O_NONBLOCK: a named pipe must not hang the app before we see what it is.
    let file = openat(folder, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
    if file < 0 { return nil }
    var info = stat()
    guard fstat(file, &info) == 0, info.st_mode & S_IFMT == S_IFREG else { close(file); return nil }
    return File(handle: FileHandle(fileDescriptor: file, closeOnDealloc: true), size: Int64(info.st_size), type: AppFiles.type(of: name))
  }

  /// Where an open folder really is, or "" if the system cannot tell.
  private static func path(of folder: Int32) -> String {
    var path = [CChar](repeating: 0, count: Int(MAXPATHLEN))
    return fcntl(folder, F_GETPATH, &path) == 0 ? String(cString: path) : ""
  }

  /// The names in a path, decoded once. Nil if any of them could mean something else
  /// to the file system than it did in the address.
  static func parts(_ encodedPath: String) -> [String]? {
    // Bytes, as the file system compares them, and not Characters: "/" and an accent after it are one
    // Character, which is not equal to "/".
    let bytes = Array(encodedPath.utf8), slash = UInt8(ascii: "/")
    guard bytes.isEmpty || bytes[0] == slash else { return nil }
    var parts = bytes.dropFirst().split(separator: slash, omittingEmptySubsequences: false).map { String(decoding: $0, as: UTF8.self) }
    if parts.last == "" { parts[parts.count - 1] = "index.html" }
    var names: [String] = []
    for part in parts {
      guard let name = part.removingPercentEncoding, !name.isEmpty, name != ".", name != "..",
            !name.utf8.contains(where: { $0 == slash || $0 == UInt8(ascii: "\\") || $0 == 0 }) else { return nil }
      names.append(name)
    }
    return names
  }

  enum Range: Equatable {
    case whole
    case part(from: Int64, to: Int64)
    /// Past the end of the file, or not to be understood. Answered with 416.
    case impossible
  }

  /// Reads a Range header. Video players ask for one range; several at once get the whole file.
  static func range(_ header: String?, size: Int64) -> Range {
    let bytes = Array((header ?? "").utf8), unit = "bytes="
    guard String(decoding: bytes.prefix(unit.count), as: UTF8.self).lowercased() == unit, !bytes.contains(UInt8(ascii: ",")) else { return .whole }
    let ends = bytes.dropFirst(unit.count).split(separator: UInt8(ascii: "-"), omittingEmptySubsequences: false)
      .map { String(decoding: $0, as: UTF8.self).trimmingCharacters(in: .whitespaces) }
    let digits = UInt8(ascii: "0")...UInt8(ascii: "9")
    guard ends.count == 2, ends != ["", ""], ends.allSatisfy({ $0.utf8.allSatisfy(digits.contains) }) else { return .impossible }
    // A number too long to read is past the end of any file.
    let from = Int64(ends[0]) ?? .max, to = Int64(ends[1]) ?? .max
    if ends[0].isEmpty { return to == 0 || size == 0 ? .impossible : .part(from: max(0, size - to), to: size - 1) }
    return from >= size || to < from ? .impossible : .part(from: from, to: min(to, size - 1))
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
