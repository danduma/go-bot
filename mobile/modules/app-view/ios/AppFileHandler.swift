import WebKit

/// Answers the web view's requests for an app's files. All calls to WebKit are made on the
/// main queue; reading is not.
final class AppFileHandler: NSObject, WKURLSchemeHandler {
  private let address: AppAddress
  private let files: AppFiles
  private let reading = DispatchQueue(label: "kami.app-view.files", qos: .userInitiated, attributes: .concurrent)
  // Answering a request WebKit has stopped raises an exception, which would close Kami.
  private var active: Set<ObjectIdentifier> = []

  init(address: AppAddress, files: AppFiles) {
    self.address = address
    self.files = files
  }

  func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
    let request = task.request
    active.insert(ObjectIdentifier(task))
    guard address.owns(request.url), ["GET", "HEAD"].contains(request.httpMethod ?? "GET"), let url = request.url,
          let path = URLComponents(url: url, resolvingAgainstBaseURL: false)?.percentEncodedPath,
          let file = files.open(path) else { return finish(task, status: address.owns(request.url) ? 404 : 403) }
    let range = AppFiles.range(request.value(forHTTPHeaderField: "Range"), size: file.size)
    let (status, fields) = address.headers(file, range)
    task.didReceive(HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: fields)!)
    var from: Int64 = 0, count = file.size
    if case .part(let first, let last) = range { from = first; count = last - first + 1 }
    if request.httpMethod == "HEAD" || range == .impossible { count = 0 }
    reading.async {
      do {
        try file.handle.seek(toOffset: UInt64(from))
        self.send(task, file, left: count)
      } catch { self.fail(task, error) }
    }
  }

  func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {
    active.remove(ObjectIdentifier(task))
  }

  /// One piece at a time, each read only after WebKit took the last, so a long video never sits in memory.
  private func send(_ task: WKURLSchemeTask, _ file: AppFiles.File, left: Int64) {
    do {
      let piece = left == 0 ? Data() : try file.handle.read(upToCount: Int(min(left, 512 * 1024))) ?? Data()
      if left > 0 && piece.isEmpty { throw CocoaError(.fileReadCorruptFile) }
      DispatchQueue.main.async {
        guard self.active.contains(ObjectIdentifier(task)) else { return }
        if left == 0 {
          self.active.remove(ObjectIdentifier(task))
          return task.didFinish()
        }
        task.didReceive(piece)
        self.reading.async { self.send(task, file, left: left - Int64(piece.count)) }
      }
    } catch { fail(task, error) }
  }

  private func fail(_ task: WKURLSchemeTask, _ error: Error) {
    DispatchQueue.main.async {
      if self.active.remove(ObjectIdentifier(task)) != nil { task.didFailWithError(error) }
    }
  }

  private func finish(_ task: WKURLSchemeTask, status: Int) {
    active.remove(ObjectIdentifier(task))
    guard let url = task.request.url,
          let response = HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1",
                                         headerFields: ["Content-Type": "text/plain", "Content-Length": "0", "Content-Security-Policy": address.policy])
    else { return task.didFailWithError(URLError(.badURL)) }
    task.didReceive(response)
    task.didFinish()
  }
}
