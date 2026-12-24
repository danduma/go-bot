import Network
import WebKit
import XCTest

private let id = "018f6d2e-0000-7000-8000-000000000001", other = "018f6d2e-0000-7000-8000-000000000002"

final class AppViewTests: XCTestCase {
  private var folder: URL!
  private var files: AppFiles!

  override func setUpWithError() throws {
    let base = FileManager.default.temporaryDirectory.appendingPathComponent("kami-app-view-\(UUID().uuidString)")
    folder = base.appendingPathComponent("app")
    try FileManager.default.createDirectory(at: folder.appendingPathComponent("assets"), withIntermediateDirectories: true)
    try write("secret", to: base.appendingPathComponent("secret.txt"))
    try write("<!doctype html><title>home</title>", to: folder.appendingPathComponent("index.html"))
    try write("0123456789", to: folder.appendingPathComponent("assets/ten.bin"))
    try write("caf\u{e9}", to: folder.appendingPathComponent("caf\u{e9} 100%.txt"))
    try FileManager.default.createSymbolicLink(at: folder.appendingPathComponent("link.txt"), withDestinationURL: base.appendingPathComponent("secret.txt"))
    try FileManager.default.createSymbolicLink(at: folder.appendingPathComponent("up"), withDestinationURL: base)
    XCTAssertEqual(mkfifo(folder.appendingPathComponent("pipe").path, 0o600), 0)
    files = try XCTUnwrap(AppFiles(folder: folder.path))
  }
  override func tearDown() { try? FileManager.default.removeItem(at: folder.deletingLastPathComponent()) }

  private func write(_ text: String, to url: URL) throws { try text.write(to: url, atomically: false, encoding: .utf8) }

  func testOpensTheAppsOwnFiles() throws {
    XCTAssertEqual(files.open("/")?.type, "text/html; charset=utf-8")
    XCTAssertEqual(files.open("/assets/ten.bin")?.size, 10)
    XCTAssertNotNil(files.open("/caf%C3%A9%20100%25.txt"))
    XCTAssertEqual(AppFiles.type(of: "worker.MJS"), "text/javascript; charset=utf-8")
    XCTAssertEqual(AppFiles.type(of: "app.wasm"), "application/wasm")
    XCTAssertEqual(AppFiles.type(of: "js"), "application/octet-stream")
  }

  func testNothingOutsideTheFolderOpens() {
    for path in ["/../secret.txt", "/%2e%2e/secret.txt", "/..%2fsecret.txt", "/assets/../../secret.txt", "/assets/%2E%2E/%2E%2E/secret.txt",
                 "/%252e%252e/secret.txt", "/..%5csecret.txt", "/link.txt", "/up/secret.txt", "/up/app/index.html", "/pipe", "/assets", "/assets/",
                 "//secret.txt", "/./index.html", "/index.html%00.png", "/%ff", "/%2", "/%zz", "index.html", "/" + folder.path + "/index.html",
                 folder.deletingLastPathComponent().path + "/secret.txt"] {
      XCTAssertNil(files.open(path), path)
    }
  }

  func testRanges() {
    XCTAssertEqual(AppFiles.range(nil, size: 10), .whole)
    XCTAssertEqual(AppFiles.range("bytes=0-1", size: 10), .part(from: 0, to: 1))
    XCTAssertEqual(AppFiles.range("bytes=4-", size: 10), .part(from: 4, to: 9))
    XCTAssertEqual(AppFiles.range("bytes=-3", size: 10), .part(from: 7, to: 9))
    XCTAssertEqual(AppFiles.range("bytes=-30", size: 10), .part(from: 0, to: 9))
    XCTAssertEqual(AppFiles.range("bytes=8-99", size: 10), .part(from: 8, to: 9))
    XCTAssertEqual(AppFiles.range("bytes=10-", size: 10), .impossible)
    XCTAssertEqual(AppFiles.range("bytes=0-", size: 0), .impossible)
    for header in ["bytes=5-2", "bytes=0-1,4-5", "bytes=-", "bytes=a-b", "lines=0-1", "bytes=99999999999999999999-"] {
      XCTAssertEqual(AppFiles.range(header, size: 10), .whole, header)
    }
  }

  func testAddresses() throws {
    for bad in ["", "a", id.uppercased(), id + "\n", id + "/", "{\(id)}", id.replacingOccurrences(of: "-", with: ""), "\(id)@b", "\(id):1"] {
      XCTAssertNil(AppAddress(id: bad, allowed: []), bad)
    }
    for outside in ["http://a.com", "https://a.com/", "https://a.com; script-src *", "https://*", "https:", "*", "https://a.com\n", "https://me@a.com", "file://a"] {
      XCTAssertNil(AppAddress(id: id, allowed: [outside]), outside)
    }
    let address = try XCTUnwrap(AppAddress(id: id, allowed: ["https://api.example.com", "wss://a.com:8443"]))
    XCTAssertTrue(address.policy.contains("default-src 'self' data: blob: https://api.example.com wss://a.com:8443;"))
    XCTAssertTrue(address.owns(URL(string: "kami-app://\(id)/a?b#c")))
    for url in ["kami-app://\(other)/", "kami-app://\(id):1/", "kami-app://me@\(id)/", "kami-app://\(id).x/", "https://\(id)/", "file:///index.html"] {
      XCTAssertFalse(address.owns(URL(string: url)), url)
    }
  }

  /// A page running in the real WebKit tries what a hostile app from the market would.
  @MainActor func testAHostilePageStaysInside() async throws {
    // Any connection to this counts, even one that sends nothing: the name alone can carry data.
    let outside = try NWListener(using: .tcp, on: .any), open = expectation(description: "listening")
    var reached = 0
    outside.newConnectionHandler = { $0.cancel(); reached += 1 }
    outside.stateUpdateHandler = { if case .ready = $0 { open.fulfill() } }
    outside.start(queue: .main)
    defer { outside.cancel() }
    await fulfillment(of: [open], timeout: 10)
    let port = try XCTUnwrap(outside.port).rawValue
    try write("export const lazy = 'lazy'", to: folder.appendingPathComponent("lazy.js"))
    try write("import { lazy } from './lazy.js'; postMessage(lazy)", to: folder.appendingPathComponent("worker.js"))
    try write("""
      <!doctype html><link rel="preconnect" href="http://127.0.0.1:\(port)"><img src="http://127.0.0.1:\(port)/image">
      <script type="module">
      const say = (name, value) => kamiNative.postMessage(JSON.stringify([name, value]))
      const attempt = async run => { try { return await run() } catch { return 'refused' } }
      const read = (url, options) => attempt(async () => { const r = await fetch(url, options); return r.ok ? await r.text() : r.status })
      say('lazy', (await import('./lazy.js')).lazy)
      say('worker', await new Promise(done => { new Worker('./worker.js', { type: 'module' }).onmessage = e => done(e.data) }))
      say('range', await read('assets/ten.bin', { headers: { Range: 'bytes=2-4' } }))
      say('missing', await read('nothing.txt'))
      say('encoded', await read('..%2fsecret.txt'))
      say('link', await read('link.txt'))
      say('other app', await read('kami-app://\(other)/'))
      say('file', await read('file:///etc/hosts'))
      say('internet', await read('https://example.com/', { mode: 'no-cors' }))
      say('webrtc', typeof RTCPeerConnection)
      say('popup', window.open('https://example.com/') === null)
      const frame = document.createElement('iframe')
      frame.srcdoc = '<script>window.webkit.messageHandlers.kamiNative.postMessage("from a frame")<\\/script>'
      await new Promise(done => { frame.onload = done; document.body.append(frame) })
      kamiNative.onmessage = e => { say('answer', e.data + window.started); location.href = 'https://example.com/gone' }
      say('ready', true)
      </script>
      """, to: folder.appendingPathComponent("index.html"))
    let address = try XCTUnwrap(AppAddress(id: id, allowed: []))
    let page = try XCTUnwrap(AppPage(address: address, folder: folder.path, startScript: "window.started = '!'"))
    defer { page.close() }
    var said: [String: AnyHashable] = [:], refused: [String] = []
    let left = expectation(description: "tried to leave")
    page.onMessage = { text in
      guard let pair = try? JSONSerialization.jsonObject(with: Data(text.utf8)) as? [AnyHashable], let name = pair[0] as? String else {
        return XCTFail("not from the page: \(text)")
      }
      said[name] = pair[1]
      if name == "ready" { XCTAssertTrue(page.post("\"quotes\" </script> \u{2028}")) }
    }
    page.onRefused = { what, url in
      refused.append("\(what.rawValue) \(url?.absoluteString ?? "")")
      if url?.path == "/gone" { left.fulfill() }
    }
    await fulfillment(of: [left], timeout: 30)
    XCTAssertEqual(said, ["lazy": "lazy", "worker": "lazy", "range": "234", "missing": 404, "encoded": 404, "link": 404, "other app": "refused",
                          "file": "refused", "internet": "refused", "webrtc": "undefined", "popup": true, "ready": true, "answer": "\"quotes\" </script> \u{2028}!"])
    // WebKit stops a window nobody tapped for by itself, so only the attempt to leave gets as far as us.
    XCTAssertEqual(refused, ["navigation https://example.com/gone"])
    XCTAssertEqual(page.webView.url, address.home)
    XCTAssertEqual(reached, 0)
  }

  @MainActor func testAFolderWithoutAnAppIsRefused() throws {
    let address = try XCTUnwrap(AppAddress(id: id, allowed: []))
    XCTAssertNil(AppPage(address: address, folder: folder.appendingPathComponent("assets").path, startScript: ""))
    XCTAssertNil(AppPage(address: address, folder: folder.appendingPathComponent("nothing").path, startScript: ""))
  }
}

/// Not a test case: XCTest empties its memory pool only after a test, and until a web view is
/// really gone its data counts as in use and cannot be deleted.
@MainActor enum StoredDataCheck {
  static func run() async throws {
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent("kami-app-view-\(UUID().uuidString)")
    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    defer { try? FileManager.default.removeItem(at: folder) }
    try """
      <script>const visits = +(localStorage.visits ?? 0); localStorage.visits = visits + 1
      const r = indexedDB.open('d', 1); let made = false; r.onupgradeneeded = () => made = true
      r.onsuccess = () => kamiNative.postMessage(visits + (made ? ' new' : ' kept'))</script>
      """.write(to: folder.appendingPathComponent("index.html"), atomically: true, encoding: .utf8)
    func visit(_ id: String) async throws -> String {
      let page = AppPage(address: AppAddress(id: id, allowed: [])!, folder: folder.path, startScript: "")!
      defer { page.close() }
      let said = await withCheckedContinuation { done in page.onMessage = { done.resume(returning: $0) } }
      // WebKit writes localStorage a moment later.
      try await Task.sleep(nanoseconds: 1_000_000_000)
      return said
    }
    func delete(_ id: String) async throws {
      for _ in 0..<50 {
        do { return try await AppPage.deleteData(of: AppAddress(id: id, allowed: [])!) } catch { try await Task.sleep(nanoseconds: 100_000_000) }
      }
      throw CocoaError(.fileWriteUnknown)
    }
    try await delete(id); try await delete(other)
    var seen = try await [visit(id), visit(other), visit(id)]
    guard seen == ["0 new", "0 new", "1 kept"] else { fatalError("Not kept per app: \(seen)") }
    try await delete(id)
    seen = try await [visit(id), visit(other)]
    guard seen == ["0 new", "1 kept"] else { fatalError("Not deleted per app: \(seen)") }
    try await delete(id); try await delete(other)
  }
}

@main enum AppViewTestRunner {
  static func main() {
    var checked = false
    Task { @MainActor in
      do { try await StoredDataCheck.run() } catch { fatalError("Stored data: \(error)") }
      checked = true
    }
    while !checked { RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.1)) }
    print("Stored data is kept per app and can be deleted")
    let suite = XCTestSuite(forTestCaseClass: AppViewTests.self)
    suite.run()
    guard let result = suite.testRun, result.executionCount == 6, result.totalFailureCount == 0 else { exit(1) }
    print("Executed 6 tests, with 0 failures")
  }
}
