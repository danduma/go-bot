import Foundation

/// Remembers which apps are in front of the person, in files, because an app can close all of Kami. One that
/// did is not opened again by itself, or Kami might never get past its start. An app that is hidden or paused
/// has no mark, and none has one while Kami is not in front: the system ends Kami there all the time.
/// Kept the same as in OpenApps.kt.
final class OpenApps {
  private let folder: URL
  private var left: Set<String>
  private var shown: [ObjectIdentifier: String] = [:]
  private var marked: Set<String> = []
  /// Whether the person is looking at Kami.
  var isInFront: Bool { didSet { update() } }

  init(folder: URL, isInFront: Bool) {
    self.folder = folder
    self.isInFront = isInFront
    try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    left = Set((try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? [])
  }

  /// False if Kami ended while this app was in front of the person, until `allow`.
  func mayOpen(_ id: String) -> Bool { !left.contains(id) }
  func allow(_ id: String) { if left.remove(id) != nil && !marked.contains(id) { mark(id, false) } }

  /// The app that runs on the screen in this view. Nil for none.
  func show(_ id: String?, in view: AnyObject) {
    shown[ObjectIdentifier(view)] = id
    update()
  }

  private func update() {
    let wanted = isInFront ? Set(shown.values) : []
    for id in marked.subtracting(wanted) { mark(id, false) }
    for id in wanted.subtracting(marked) { mark(id, true) }
    marked = wanted
  }

  private func mark(_ id: String, _ isShown: Bool) {
    let file = folder.appendingPathComponent(id)
    // On a full phone the app still opens, only without this.
    if isShown { FileManager.default.createFile(atPath: file.path, contents: nil) } else { try? FileManager.default.removeItem(at: file) }
  }
}
