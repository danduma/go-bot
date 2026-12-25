import Foundation

/// Remembers which apps are open, in files, because an app can close all of Kami. One that did is not
/// opened again by itself, or Kami might never get past its start. Kept the same as in OpenApps.kt.
final class OpenApps {
  private let folder: URL
  private var open: [String] = []
  private var left: Set<String>

  init(folder: URL) {
    self.folder = folder
    try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    left = Set((try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? [])
  }

  /// False if Kami ended while this app was open in front of the person, until `allow`.
  func mayOpen(_ id: String) -> Bool { !left.contains(id) }
  func allow(_ id: String) { if left.remove(id) != nil { mark(id, false) } }

  func opened(_ id: String) { open.append(id); mark(id, true) }
  func closed(_ id: String) {
    if let index = open.firstIndex(of: id) { open.remove(at: index) }
    if !open.contains(id) { mark(id, false) }
  }

  /// The system ends apps in the background all the time. That is no fault of theirs.
  func background() { for id in open { mark(id, false) } }
  func foreground() { for id in open { mark(id, true) } }

  private func mark(_ id: String, _ isOpen: Bool) {
    let file = folder.appendingPathComponent(id)
    if isOpen { FileManager.default.createFile(atPath: file.path, contents: nil) } else { try? FileManager.default.removeItem(at: file) }
  }
}
