import Foundation

/// Who an app is to the web view, and which addresses it may reach.
struct AppAddress {
  static let scheme = "kami-app"
  let id: String
  let uuid: UUID
  let allowed: [String]

  /// Nil if the ID or an address could be read as something else inside an address or a policy.
  init?(id: String, allowed: [String]) {
    // Lower case only: WebKit does not fold the case of a host under a custom scheme,
    // so "A" and "a" would be two origins on iOS and one on Android.
    // WebKit ends the process when asked for the store of the all-zero ID.
    guard let uuid = UUID(uuidString: id), uuid.uuidString.lowercased() == id, uuid != UUID(uuid: UUID_NULL),
          // \z and not $, which would let a line break through.
          allowed.allSatisfy({ $0.range(of: "^(https|wss)://[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?\\z", options: .regularExpression) != nil })
    else { return nil }
    self.id = id
    self.uuid = uuid
    self.allowed = allowed
  }

  var home: URL { URL(string: "\(AppAddress.scheme)://\(id)/")! }

  /// True for the app's own files.
  func owns(_ url: URL?) -> Bool {
    guard let url, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return false }
    return parts.scheme == AppAddress.scheme && parts.host == id && parts.port == nil && parts.user == nil && parts.password == nil
  }

  /// Sent with every file, so that workers are held to it as well. Kept the same as in AppAddress.kt.
  /// Allowed addresses give data, pictures and sound, never code: what runs is what was published.
  var policy: String {
    let outside = allowed.map { " " + $0 }.joined()
    return [
      "default-src 'self' data: blob:" + outside,
      "script-src 'self' 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval' data: blob:",
      "style-src 'self' 'unsafe-inline' data: blob:",
      "worker-src 'self' data: blob:",
      "frame-src 'none'", "object-src 'none'", "form-action 'self'", "base-uri 'self'",
    ].joined(separator: "; ")
  }

  /// The same rule for WebKit's network layer. It also stops what a page policy does not cover,
  /// such as `<link rel="preconnect">`, which could carry data out in a host name.
  var networkRules: String {
    func rule(_ filter: String, _ action: String) -> [String: Any] { ["trigger": ["url-filter": filter], "action": ["type": action]] }
    let ours = ["\(AppAddress.scheme)://\(id)/", "data:", "blob:"] + allowed.map { $0 + "/" }
    let rules = [rule(".*", "block")] + ours.map { rule("^" + NSRegularExpression.escapedPattern(for: $0), "ignore-previous-rules") }
    return String(decoding: try! JSONSerialization.data(withJSONObject: rules), as: UTF8.self)
  }

  func headers(_ file: AppFiles.File, _ range: AppFiles.Range) -> (status: Int, fields: [String: String]) {
    var fields = [
      "Content-Type": file.type, "Content-Security-Policy": policy, "X-Content-Type-Options": "nosniff",
      "Referrer-Policy": "no-referrer", "Cache-Control": "no-cache", "Accept-Ranges": "bytes",
    ]
    switch range {
    case .whole:
      fields["Content-Length"] = String(file.size)
      return (200, fields)
    case .part(let from, let to):
      fields["Content-Length"] = String(to - from + 1)
      fields["Content-Range"] = "bytes \(from)-\(to)/\(file.size)"
      return (206, fields)
    case .impossible:
      fields["Content-Length"] = "0"
      fields["Content-Range"] = "bytes */\(file.size)"
      return (416, fields)
    }
  }
}
