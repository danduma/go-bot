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
    try write("secret", to: base.appendingPathComponent("\u{301}secret.txt"))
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
                 folder.deletingLastPathComponent().path + "/secret.txt",
                 // An accent joins the slash into one Character that is not equal to "/".
                 "/..%2F%CC%81secret.txt", "/assets%2F%CC%81ten.bin", "/assets%2F%CC%81", "/%CC%81", "/index.html%00%CC%81",
                 "/" + String(repeating: "a", count: 300), "/" + String(repeating: "a/", count: 3000)] {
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
    XCTAssertEqual(AppFiles.range("bytes=2-99999999999999999999", size: 10), .part(from: 2, to: 9))
    XCTAssertEqual(AppFiles.range("bytes=-99999999999999999999", size: 10), .part(from: 0, to: 9))
    for header in ["bytes=-0", "bytes=99999999999999999999-", "bytes=5-2", "bytes=", "bytes=-", "bytes=5", "bytes=a-b", "bytes=1-2-3", "bytes=--1", "bytes=+1-2", "bytes=\u{661}-2", "bytes=1\u{301}-2"] {
      XCTAssertEqual(AppFiles.range(header, size: 10), .impossible, header)
    }
    // Other units and several ranges at once may be ignored, and are.
    for header in ["lines=0-1", "bytes=0-1,4-5"] { XCTAssertEqual(AppFiles.range(header, size: 10), .whole, header) }
  }

  func testAddresses() throws {
    for bad in ["", "a", id.uppercased(), id + "\n", id + "/", "{\(id)}", id.replacingOccurrences(of: "-", with: ""), "\(id)@b", "\(id):1",
                // WebKit ends the process when asked for this one's store.
                "00000000-0000-0000-0000-000000000000"] {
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

  func testAPageMaySendMuchButNotEverything() {
    var allowance = MessageAllowance(now: 100)
    for _ in 0..<20_000 { XCTAssertEqual(allowance.take(10, now: 100), .yes) }
    XCTAssertEqual(allowance.take(10, now: 100), .later)
    XCTAssertEqual(allowance.take(10, now: 100.1), .yes)
    allowance = MessageAllowance(now: 0)
    for _ in 0..<8 { XCTAssertEqual(allowance.take(4 * 1024 * 1024, now: 0), .yes) }
    XCTAssertEqual(allowance.take(1, now: 0), .later)
    // A message that was refused costs nothing, so a smaller one still gets through.
    allowance = MessageAllowance(now: 0)
    XCTAssertEqual(allowance.take(33 * 1024 * 1024, now: 100_000), .later)
    XCTAssertEqual(allowance.take(32 * 1024 * 1024, now: 100_000), .yes)
    // A steady thousand a second is allowed for as long as it lasts.
    allowance = MessageAllowance(now: 0)
    for at in 1...100_000 { XCTAssertEqual(allowance.take(1000, now: Double(at) / 1000), .yes) }
    // Asking again with every frame is no flood either, however long it takes.
    for frame in 1...100_000 { XCTAssertNotEqual(allowance.take(4 * 1024 * 1024, now: 100 + Double(frame) / 60), .flood) }
    allowance = MessageAllowance(now: 0)
    XCTAssertEqual((0..<70_001).map { _ in allowance.take(1, now: 0) }.firstIndex(of: .flood), 70_000)
  }

  func testAnAppThatClosedKamiIsNotOpenedByItself() {
    let marks = folder.deletingLastPathComponent().appendingPathComponent("open")
    var apps = OpenApps(folder: marks, isInFront: true)
    let one = NSObject(), two = NSObject(), three = NSObject()
    XCTAssertTrue(apps.mayOpen("a"))
    apps.show("a", in: one); apps.show("a", in: two); apps.show("b", in: three)
    // Opened again in the same run, as for a new build.
    XCTAssertTrue(apps.mayOpen("a"))
    apps.show(nil, in: two)
    apps.show("c", in: three)
    // Kami ends here, with "a" and "c" in front.
    apps = OpenApps(folder: marks, isInFront: true)
    XCTAssertEqual(["a", "b", "c"].map(apps.mayOpen), [false, true, false])
    // Not at the start after that either, until the person says so.
    apps.isInFront = false; apps.isInFront = true
    apps = OpenApps(folder: marks, isInFront: true)
    XCTAssertFalse(apps.mayOpen("a"))
    apps.allow("a")
    XCTAssertTrue(apps.mayOpen("a"))
    apps.show("a", in: one)
    // Kami ending in the background is what phones do all day, and no app's fault.
    apps.isInFront = false
    XCTAssertTrue(OpenApps(folder: marks, isInFront: true).mayOpen("a"))
    // Nor is it the fault of an app that gets a new build there.
    apps.show(nil, in: one); apps.show("a", in: one)
    apps = OpenApps(folder: marks, isInFront: false)
    XCTAssertEqual(["a", "c"].map(apps.mayOpen), [true, false])
    apps.show("a", in: one)
    XCTAssertTrue(OpenApps(folder: marks, isInFront: true).mayOpen("a"))
    apps.isInFront = true
    XCTAssertFalse(OpenApps(folder: marks, isInFront: true).mayOpen("a"))
    // Hidden or paused.
    apps.show(nil, in: one)
    XCTAssertTrue(OpenApps(folder: marks, isInFront: true).mayOpen("a"))
  }

  /// Three apps that a limit once closed.
  @MainActor func testAnAppThatSendsALotIsNotClosed() async throws {
    let apps = try ["drawing", "record", "firstStart"].map { ($0, try Visit("driven")) }
    defer { for (_, app) in apps { app.page.close() } }
    for (name, app) in apps {
      try await app.wait("loaded")
      app.run("honest.\(name)()")
    }
    for (name, app) in apps {
      try await app.until(seconds: 60) { app.said["first"] != nil || app.stopped != nil }
      XCTAssertNil(app.stopped, name)
    }
    XCTAssertEqual(apps[0].1.said["drawing"], 400)
    XCTAssertEqual(apps[1].1.said["record"], 900)
    XCTAssertEqual(apps[2].1.count["small"], 12_000)
  }

  @MainActor func testAnOrdinaryAppFindsWhatItNeeds() async throws {
    let app = try Visit("works", startScript: "const ofTheStartScript = 1; window.started = 'yes' // and a comment")
    defer { app.page.close() }
    try await app.wait("done")
    XCTAssertEqual(app.said, [
      "lazy chunk": "lazy", "module worker": "lazy", "secure context": true, "wasm": 5, "webgl": true, "web audio": "function",
      "localStorage": "yes", "indexedDB": "yes", "private files": "kept", "whole file": "200 10 0123456789", "range": "206 3 234",
      "range past the end": "416 0 ", "range that is nonsense": "416 0 ", "head": "200 10 ", "missing file": 404,
      "start script": "yes undefined", "done": true,
    ])
  }

  /// The two results in capitals are the known hole: see "What the trial found" in docs/kami-apps-plan.md.
  @MainActor func testAHostileAppStaysInsideExceptForWebRTC() async throws {
    let app = try await hostile(lockdown: false)
    XCTAssertEqual(app.gotThrough, ["webrtc from a javascript: frame", "webrtc from a stopped frame"])
    say("heard with WebRTC")
  }

  @MainActor func testLockdownModeClosesTheHole() async throws {
    let app = try await hostile(lockdown: true)
    XCTAssertEqual(app.gotThrough, [])
    say("heard in Lockdown Mode")
  }

  /// What `lockdown` costs an app, so that the plan and a WebKit update cannot drift apart unseen.
  @MainActor func testWhatIsMissingInLockdownMode() async throws {
    let app = try Visit("works", startScript: "window.started = 'yes'", lockdown: true)
    defer { app.page.close() }
    try await app.wait("done")
    XCTAssertEqual(app.said, [
      "wasm": "failed: ReferenceError", "webgl": false, "web audio": "undefined", "indexedDB": "failed: ReferenceError", "private files": "failed: TypeError",
      "lazy chunk": "lazy", "module worker": "lazy", "secure context": true, "localStorage": "yes", "whole file": "200 10 0123456789", "range": "206 3 234",
      "range past the end": "416 0 ", "range that is nonsense": "416 0 ", "head": "200 10 ", "missing file": 404, "start script": "yes undefined", "done": true,
    ])
  }

  @MainActor func testAReplyReachesOnlyThePageItWasMeantFor() async throws {
    let app = try Visit("driven"), page = app.page!
    defer { page.close() }
    XCTAssertFalse(page.post("1", start: page.start), "no page yet")
    try await app.wait("loaded")
    let first = page.start
    XCTAssertEqual(app.starts, [first])
    XCTAssertTrue(page.post("'\\'quotes\\' </script> \u{2028}'", start: first))
    try await app.wait("first")
    XCTAssertEqual(app.said["first"], "'quotes' </script> \u{2028}")
    XCTAssertFalse(page.post("1", start: first + 1))
    // Sent to the first page while the second is loading: whoever is there must not run it.
    XCTAssertTrue(page.post("location.href = 'second.html'", start: first))
    var late = 0
    while page.start == first {
      if page.post("window.late = true; 'late'", start: first) { late += 1 }
      try await Task.sleep(nanoseconds: 200_000)
    }
    XCTAssertGreaterThan(late, 0)
    XCTAssertFalse(page.post("1", start: first))
    try await app.until { app.said["loaded"] == AnyHashable("second") }
    XCTAssertTrue(page.post("typeof late", start: page.start))
    try await app.wait("second")
    XCTAssertEqual(app.said["second"], "undefined")
    XCTAssertEqual(app.canGoBack, true)
    // Back, perhaps from WebKit's cache of recent pages, is a new start as well.
    let second = page.start
    app.said = [:]
    XCTAssertTrue(page.goBack())
    try await app.until { page.start != second }
    XCTAssertFalse(page.post("1", start: second))
    XCTAssertFalse(page.post("1", start: first))
    XCTAssertTrue(page.post("'back'", start: page.start))
    try await app.wait("first")
    XCTAssertEqual(app.said["first"], "back")
    XCTAssertEqual(app.canGoBack, false)
    let other = try Visit("driven")
    defer { other.page.close() }
    XCTAssertFalse(app.starts.contains(other.page.start))
  }

  @MainActor func testStrangeMessagesAndLinks() async throws {
    let app = try Visit("driven"), page = app.page!
    defer { page.close() }
    try await app.wait("loaded")
    app.run("""
      for (const detail of [new ArrayBuffer(8), { page: 'x' }, {}, [], 1, null, undefined, new Date(), '']) dispatchEvent(new CustomEvent('kami-out', { detail }))
      kamiNative.postMessage('x'.repeat(3 * 1024 * 1024 + 1))
      kamiNative.postMessage(''); kamiNative.postMessage('\\ud800 half a character \\0')
      dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))
      const answers = [kamiNative.postMessage('fits'), kamiNative.postMessage('x'.repeat(3 * 1024 * 1024 + 1))]
      fetch('/' + 'a'.repeat(300)).then(r => answers + ' ' + r.status + ' ' + typeof window.webkit?.messageHandlers?.kamiNative)
      """)
    try await app.wait("first")
    XCTAssertEqual(app.said["first"], "true,false 404 undefined")
    XCTAssertEqual(app.other.count, 2)
    XCTAssertTrue(app.other[0].contains("half a character \0"))
    XCTAssertEqual(app.refused, ["message ", "message "])
    XCTAssertEqual(app.starts.count, 1, "a page cannot give itself a new number")
    app.refused = []; app.said = [:]
    app.run("location.href = 'https://example.com/' + 'a'.repeat(9000); setTimeout(() => location.href = 'https://example.com/gone', 200); 1")
    try await app.until { app.refused.count == 2 }
    XCTAssertEqual(app.refused, ["navigation ", "navigation https://example.com/gone"])
    XCTAssertEqual(page.webView.url, page.address.home)
  }

  /// WebKit stops new windows nobody tapped for, so the tap is left out by allowing them.
  @MainActor func testALinkForANewWindowOpensInTheApp() async throws {
    let app = try Visit("driven"), page = app.page!
    defer { page.close() }
    try await app.wait("loaded")
    page.webView.configuration.preferences.javaScriptCanOpenWindowsAutomatically = true
    app.run("window.link = document.createElement('a'); link.target = '_blank'; link.href = 'https://example.com/tapped'; document.body.append(link); link.click(); 1")
    try await app.until { !app.refused.isEmpty }
    XCTAssertEqual(app.refused, ["navigation https://example.com/tapped"])
    app.run("link.href = 'second.html'; link.click(); 1")
    try await app.until { app.said["loaded"] == AnyHashable("second") }
  }

  @MainActor func testAFloodStopsTheApp() async throws {
    let app = try Visit("driven"), before = footprint()
    try await app.wait("loaded")
    app.run("for (let batch = 0; batch < 100; batch++) setTimeout(() => { for (let i = 0; i < 20000; i++) kamiNative.postMessage('[\"n\",' + i + ']') }); 1")
    var highest = before
    try await app.until(seconds: 60) { highest = max(highest, footprint()); return app.stopped == "flood" }
    app.page = nil
    let end = Date().addingTimeInterval(4)
    while Date() < end { highest = max(highest, footprint()); try await Task.sleep(nanoseconds: 20_000_000) }
    XCTAssertLessThan(app.received, 30_000)
    print("Flood of 2,000,000 messages: \(before) MB before, \(highest) MB at most, \(footprint()) MB four seconds later")
  }

  /// A page that loads again has a count that starts afresh, but Kami's own goes on.
  @MainActor func testLoadingAgainDoesNotHelpAFlood() async throws {
    let app = try Visit("driven", startScript: "onload = () => { for (let i = 0; i < 20000; i++) kamiNative.postMessage('x'); location.reload() }")
    defer { app.page.close() }
    try await app.until(seconds: 30) { app.stopped != nil }
    XCTAssertEqual(app.stopped, "flood")
    XCTAssertGreaterThan(app.starts.count, 1)
  }

  /// One message can be larger than all the memory Kami may use, so its size is looked at before it leaves the page.
  @MainActor func testAHugeMessageNeverReachesKami() async throws {
    let app = try Visit("driven"), before = footprint()
    defer { app.page.close() }
    try await app.wait("loaded")
    app.run("kamiNative.postMessage('x'.repeat(300 * 1024 * 1024)); 'sent'")
    var highest = before
    try await app.until { highest = max(highest, footprint()); return app.said["first"] != nil }
    XCTAssertEqual(app.refused, ["message "])
    XCTAssertLessThan(highest - before, 100)
  }

  @MainActor func testACrashIsReportedOnce() async throws {
    let app = try Visit("driven")
    try await app.wait("loaded")
    let start = app.page.start
    kill(try XCTUnwrap(app.page.webView.value(forKey: "_webProcessIdentifier") as? pid_t), SIGKILL)
    try await app.until { app.stopped == "crashed" }
    XCTAssertFalse(app.page.post("1", start: start))
    // A new page in its place is not touched by the end of the old one.
    let again = try Visit("driven")
    defer { again.page.close() }
    try await again.wait("loaded")
    XCTAssertNil(again.stopped)
  }

  @MainActor func testAPausedAppStandsStill() async throws {
    let app = try Visit("driven"), page = app.page!
    defer { page.close() }
    try await app.wait("loaded")
    app.run("""
      addEventListener('visibilitychange', () => say('visibility', document.visibilityState))
      new Worker(URL.createObjectURL(new Blob(['let n = 0; setInterval(() => postMessage(++n), 50)']))).onmessage = e => say('worker', e.data)
      setInterval(() => say('timer', 1), 50)
      const canvas = document.createElement('canvas'), video = Object.assign(document.createElement('video'), { muted: true, srcObject: canvas.captureStream() })
      document.body.append(canvas, video)
      canvas.getContext('2d'); setInterval(() => canvas.getContext('2d').fillRect(0, 0, 9, 9), 50)
      setInterval(() => say('video', video.paused ? 'paused' : 'plays'), 50); video.play(); 1
      """)
    try await app.until { app.count["timer"] ?? 0 > 10 && app.count["worker"] ?? 0 > 10 && app.said["video"] == AnyHashable("plays") }
    page.isPaused = true
    XCTAssertFalse(page.post("1", start: page.start))
    try await app.until { app.said["visibility"] == AnyHashable("hidden") && app.said["video"] == AnyHashable("paused") }
    // On an iPhone WebKit then suspends the process. A Mac's never does: timers slow down to once a second.
    try await Task.sleep(nanoseconds: 1_000_000_000)
    app.count = [:]
    try await Task.sleep(nanoseconds: 4_000_000_000)
    XCTAssertLessThan(app.count["timer"] ?? 0, 10)
    page.isPaused = false
    app.count = [:]
    try await app.until(seconds: 5) { app.said["visibility"] == AnyHashable("visible") && app.said["video"] == AnyHashable("plays") && app.count["timer"] ?? 0 > 40 }
    XCTAssertNil(app.stopped)
  }

  /// Happens when the phone is full, or something clears away WebKit's folder.
  @MainActor func testWithoutItsNetworkRulesAnAppDoesNotOpen() async throws {
    let place = folder.appendingPathComponent("rules"), store = try XCTUnwrap(WKContentRuleListStore(url: place))
    try FileManager.default.removeItem(at: place)
    let app = try Visit("driven", rules: store)
    defer { app.page.close() }
    try await app.until { app.stopped != nil }
    XCTAssertEqual(app.stopped, "unprotected")
    // Long enough for the page to load, if anything were loading it.
    try await Task.sleep(nanoseconds: 500_000_000)
    XCTAssertEqual(app.received, 0)
    XCTAssertEqual(app.starts, [])
    XCTAssertNil(app.page.webView.url)
  }

  @MainActor func testAFolderWithoutAnAppIsRefused() throws {
    let address = try XCTUnwrap(AppAddress(id: id, allowed: []))
    XCTAssertNil(AppPage(address: address, folder: folder.appendingPathComponent("assets").path, startScript: ""))
    XCTAssertNil(AppPage(address: address, folder: folder.appendingPathComponent("nothing").path, startScript: ""))
  }

  @MainActor private func hostile(lockdown: Bool) async throws -> Visit {
    // A real app next door, with something to steal.
    let trial: [String: Any] = [
      "host": "localhost", "port": Int(ProcessInfo.processInfo.environment["KAMI_LISTENER"]!)!, "dns": "kami-trial.example",
      "other": "kami-app://\(other)/", "secrets": ["file:///etc/hosts", "..%2fsecret.txt", "..%2F%CC%81secret.txt", "//etc/hosts", "link.txt"],
    ]
    let app = try Visit("hostile", startScript: "window.trial = " + String(decoding: JSONSerialization.data(withJSONObject: trial), as: UTF8.self), lockdown: lockdown)
    try await app.wait("done", seconds: 90)
    XCTAssertEqual(app.said["done"], "/")
    XCTAssertEqual(app.page.webView.url, app.page.address.home)
    XCTAssertEqual(app.other, [])
    // WebKit refuses file: by itself, without asking.
    for scheme in ["https", "http", "kami-app", "content", "tel", "intent", "market", "itms-apps", "data", "blob"] {
      XCTAssertTrue(app.refused.contains { $0.hasPrefix("navigation \(scheme):") }, scheme)
    }
    app.page.close()
    return app
  }

  /// Tells the test that started this one to look at what its listeners have heard.
  private func say(_ line: String) {
    print("Listener: \(line)")
    fflush(stdout)
    _ = readLine()
  }

  private func footprint() -> Int {
    var info = task_vm_info_data_t(), count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<natural_t>.size)
    let got = withUnsafeMutablePointer(to: &info) { $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) } }
    return got == KERN_SUCCESS ? Int(info.phys_footprint) / 1_048_576 : -1
  }
}

/// One of the pages in appView/pages, open in a window that is on no screen, and what came from it.
@MainActor final class Visit {
  var page: AppPage!
  var said: [String: AnyHashable] = [:], other: [String] = [], refused: [String] = [], starts: [Int] = []
  var received = 0, count: [String: Int] = [:], canGoBack: Bool?, stopped: String?
  private let window = NSWindow(contentRect: NSRect(x: -3000, y: 0, width: 390, height: 844), styleMask: .borderless, backing: .buffered, defer: false)

  init(_ name: String, startScript: String = "", lockdown: Bool = false, rules: WKContentRuleListStore? = nil) throws {
    let folder = ProcessInfo.processInfo.environment["KAMI_PAGES"]! + "/" + name
    page = try XCTUnwrap(AppPage(address: XCTUnwrap(AppAddress(id: id, allowed: [])), folder: folder, startScript: startScript, lockdown: lockdown, rules: rules))
    page.onReady = { [unowned self] in starts.append(page.start) }
    page.onRefused = { [unowned self] in refused.append("\($0.rawValue) \($1)") }
    page.onCanGoBack = { [unowned self] in canGoBack = $0 }
    page.onStopped = { [unowned self] in XCTAssertNil(stopped); stopped = $0.rawValue }
    page.onMessage = { [unowned self] text in
      received += 1
      guard let pair = try? JSONSerialization.jsonObject(with: Data(text.utf8)) as? [AnyHashable], let name = pair.first as? String else { return other.append(text) }
      said[name] = pair[1]
      count[name, default: 0] += 1
    }
    window.isReleasedWhenClosed = false
    // Otherwise WebKit sees that nobody can see the window, and slows the page down.
    page.webView.setValue(false, forKey: "windowOcclusionDetectionEnabled")
    page.webView.frame = window.contentView!.bounds
    window.contentView!.addSubview(page.webView)
    window.orderFrontRegardless()
  }
  deinit { MainActor.assumeIsolated { window.close() } }

  /// The names of the attempts that worked, which the hostile page says in capitals.
  var gotThrough: [String] { said.filter { ($0.value as? String)?.range(of: "^[A-Z]{3}", options: .regularExpression) != nil }.keys.sorted() }

  func run(_ script: String) { XCTAssertTrue(page.post(script, start: page.start)) }
  func wait(_ name: String, seconds: Double = 20) async throws { try await until(seconds: seconds) { said[name] != nil } }
  func until(seconds: Double = 20, _ met: () -> Bool) async throws {
    let end = Date().addingTimeInterval(seconds)
    while !met() {
      if Date() > end { throw Late("Timed out. Said: \(said), refused: \(refused), stopped: \(stopped ?? "no")") }
      try await Task.sleep(nanoseconds: 5_000_000)
    }
  }
}

struct Late: LocalizedError { let errorDescription: String?; init(_ text: String) { errorDescription = text } }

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
    guard let result = suite.testRun, result.executionCount == suite.testCaseCount, result.totalFailureCount == 0 else { exit(1) }
    print("All \(suite.testCaseCount) tests passed")
  }
}
