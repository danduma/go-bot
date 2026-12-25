import WebKit
#if os(iOS)
typealias PlatformView = UIView
#else
typealias PlatformView = NSView
#endif

/// One running app: a web view that can load the app's own files and nothing else.
/// It has no part of Expo or UIKit's views in it, so the tests can run it on a Mac.
@MainActor
final class AppPage: NSObject {
  enum Refusal: String { case navigation, download, message }
  enum Stop: String { case crashed, flood, unprotected }

  /// Longer messages are refused. Kept the same as in AppPage.kt.
  static let longestMessage = 3 * 1024 * 1024
  /// The app chooses the address in a refusal, and it goes to Kami's own code.
  static let longestAddress = 8 * 1024
  private static let channel = "kamiNative"
  // Kami's half of the channel runs in a script world of its own. The page cannot reach the way to Kami
  // from there or from a frame, so it cannot get around the look at the length and the count: a message is
  // copied into Kami's memory whole, and one can be larger than all the memory Kami may use. The count is
  // the one of MessageAllowance, kept here so that the page gets its answer at once.
  private static let world = WKContentWorld.world(name: "kami")
  // Each loaded page has a name, so that text meant for the page before it is not given to it.
  // A page that comes back from WebKit's cache of recent pages runs no scripts again, only `pageshow`.
  private static let ourHalf = """
    (() => {
      const native = window.webkit.messageHandlers.\(channel), hello = () => native.postMessage({ page: window.kamiPage })
      window.kamiPage = crypto.randomUUID()
      const most = [\(MessageAllowance.messages), \(MessageAllowance.characters), \(MessageAllowance.refusals)]
      const perSecond = [\(MessageAllowance.messagesPerSecond), \(MessageAllowance.charactersPerSecond), \(MessageAllowance.refusalsPerSecond)]
      let left = most, last = performance.now(), isFlood = false
      const mayGo = length => {
        const now = performance.now(), passed = Math.max(0, now - last) / 1000
        last = now
        left = left.map((amount, i) => Math.min(most[i], amount + passed * perSecond[i]))
        if (left[0] >= 1 && left[1] >= length) { left[0] -= 1; left[1] -= length; return true }
        if (left[2] >= 1) left[2] -= 1
        else { isFlood = true; native.postMessage({ flood: true }) }
        return false
      }
      // Cancelling the event tells the page that its message has gone. Not the other way round: WebKit does not
      // promise to run this before the start script, and a message sent before it hears anything is lost.
      addEventListener('kami-out', event => {
        const { detail } = event
        if (typeof detail !== 'string' || isFlood) return
        const isLong = detail.length > \(longestMessage)
        if (!mayGo(isLong ? 0 : detail.length)) return
        native.postMessage(isLong ? { tooLong: true } : detail)
        if (!isLong) event.preventDefault()
      })
      // Trusted: from WebKit, not made by the page.
      addEventListener('pageshow', event => { if (event.isTrusted && event.persisted) hello() })
      hello()
    })()
    """
  private static let pagesHalf = """
    (() => {
      const channel = { onmessage: null, postMessage(text) { return !dispatchEvent(new CustomEvent('kami-out', { detail: `${text}`, cancelable: true })) } }
      addEventListener('kami-in', event => channel.onmessage?.({ data: event.detail }))
      Object.defineProperty(window, '\(channel)', { value: channel })
    })()
    """

  // Outside Lockdown Mode nothing turns WebRTC off, and neither the policy nor the network rules reach it.
  // A frame still loading has its first moment before this runs: see "What the trial found" in docs/kami-apps-plan.md.
  private static let withoutWebRTC = "delete window.RTCPeerConnection; delete window.webkitRTCPeerConnection"

  // One count for all apps, so that no two pages ever have the same number.
  private static var starts = 0
  private static func nextStart() -> Int { starts += 1; return starts }

  let webView: WKWebView
  let address: AppAddress
  /// A new number for each page that loads. What was said to or by an earlier page can be told by it.
  private(set) var start = AppPage.nextStart()
  var onReady: () -> Void = {}
  var onMessage: (String) -> Void = { _ in }
  var onRefused: (Refusal, String) -> Void = { _, _ in }
  var onCanGoBack: (Bool) -> Void = { _ in }
  var onStopped: (Stop) -> Void = { _ in }
  // The name the loaded page gave itself. Nil while there is no page to hear anything.
  private var listener: String?
  // Each page counts for itself, and starts afresh when it loads again. This counts for all of them and for
  // links, and is wider, so that it never refuses what the page was just told has gone.
  private var allowance = MessageAllowance(now: ProcessInfo.processInfo.systemUptime, times: 2)
  private var isClosed = false
  private var back: NSKeyValueObservation?
  private weak var place: PlatformView?

  /// Nil if the folder cannot be opened or has no index.html.
  /// `lockdown` is Apple's Lockdown Mode for this page alone. It takes away WebRTC, and also WebAssembly,
  /// WebGL and more: see docs/kami-apps-plan.md.
  init?(address: AppAddress, folder: String, startScript: String, lockdown: Bool = false, rules store: WKContentRuleListStore? = nil) {
    guard let files = AppFiles(folder: folder), files.open("/") != nil else { return nil }
    self.address = address
    let settings = WKWebViewConfiguration()
    settings.setURLSchemeHandler(AppFileHandler(address: address, files: files), forURLScheme: AppAddress.scheme)
    // A store of its own, because WebKit cannot list or delete what one custom-scheme origin keeps in
    // the shared store. On iOS 16 apps share it, still each under its own origin.
    if #available(iOS 17, *) { settings.websiteDataStore = WKWebsiteDataStore(forIdentifier: address.uuid) }
    settings.preferences.javaScriptCanOpenWindowsAutomatically = false
    // As in Safari: sound waits for a tap, silent video does not. With .all a video does not even load before one.
    settings.mediaTypesRequiringUserActionForPlayback = .audio
    // Only ever turned on: turning it off for someone who has it on in Settings raises an exception.
    if lockdown { settings.defaultWebpagePreferences.isLockdownModeEnabled = true }
    #if os(iOS)
    settings.allowsInlineMediaPlayback = true
    settings.dataDetectorTypes = []
    #endif
    webView = WKWebView(frame: .zero, configuration: settings)
    super.init()
    let scripts = settings.userContentController
    scripts.add(Messages(self), contentWorld: AppPage.world, name: AppPage.channel)
    scripts.addUserScript(WKUserScript(source: AppPage.ourHalf, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: AppPage.world))
    scripts.addUserScript(WKUserScript(source: AppPage.withoutWebRTC, injectionTime: .atDocumentStart, forMainFrameOnly: false))
    for source in [AppPage.pagesHalf, "(() => {\n\(startScript)\n})()"] {
      scripts.addUserScript(WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true))
    }
    webView.navigationDelegate = self
    webView.uiDelegate = self
    webView.allowsBackForwardNavigationGestures = true
    // A preview would load the outside page of a link that was only held down.
    webView.allowsLinkPreview = false
    back = webView.observe(\.canGoBack, options: [.new]) { [weak self] webView, _ in
      MainActor.assumeIsolated { if let self, !self.isClosed { self.onCanGoBack(webView.canGoBack) } }
    }
    // Nothing loads before the rules are in place, and nothing at all if they cannot be: WebKit
    // writes them to a file, which fails on a full phone.
    (store ?? .default()).compileContentRuleList(forIdentifier: "kami-app-view", encodedContentRuleList: address.networkRules) { [weak self] rules, error in
      guard let self, !self.isClosed else { return }
      guard let rules else { NSLog("Kami app view: %@", String(describing: error)); return self.stop(.unprotected) }
      scripts.add(rules)
      self.webView.load(URLRequest(url: address.home))
    }
  }

  /// False if that page is not there to hear it.
  func post(_ text: String, start: Int) -> Bool {
    guard let listener, start == self.start, !isPaused else { return false }
    // The page may be replaced while this is on its way, so its name is checked again on arrival.
    webView.callAsyncJavaScript("if (window.kamiPage === page) dispatchEvent(new CustomEvent('kami-in', { detail: data }))",
                                arguments: ["data": text, "page": listener], in: nil, in: AppPage.world)
    return true
  }

  /// Stops sound and, from iOS 17, scripts. Up to iOS 16 scripts only slow down.
  var isPaused = false {
    didSet {
      if isPaused == oldValue { return }
      webView.setAllMediaPlaybackSuspended(isPaused)
      if isPaused {
        #if os(iOS)
        // In the background iOS stops all of Kami, and the picture it keeps of it should show the app.
        if UIApplication.shared.applicationState != .active { return }
        #endif
        // WebKit suspends a page that is in no window.
        place = webView.superview
        webView.removeFromSuperview()
      } else if let place, webView.superview == nil {
        webView.frame = place.bounds
        place.addSubview(webView)
      }
    }
  }

  func goBack() -> Bool { webView.goBack() != nil }

  /// Deletes what an app kept in the web view. Fails while the app is still open, and on iOS 16.
  static func deleteData(of address: AppAddress) async throws {
    guard #available(iOS 17, *) else { throw CocoaError(.featureUnsupported) }
    // Asked for before any other use of WebKit, the next call crashes (iOS 26, macOS 15). This starts WebKit.
    _ = WKWebsiteDataStore.nonPersistent()
    try await WKWebsiteDataStore.remove(forIdentifier: address.uuid)
  }

  func close() {
    isClosed = true
    listener = nil
    webView.stopLoading()
    webView.configuration.userContentController.removeAllScriptMessageHandlers()
    webView.removeFromSuperview()
  }

  private func stop(_ reason: Stop) {
    if isClosed { return }
    close()
    onStopped(reason)
  }

  /// False if this is too much for now, or the page is closed. Closes it if it goes far beyond what it may send.
  private func mayHandle(_ length: Int) -> Bool {
    if isClosed { return false }
    let answer = allowance.take(length, now: ProcessInfo.processInfo.systemUptime)
    if answer == .flood { stop(.flood) }
    return answer == .yes
  }

  private func refuse(_ what: Refusal, _ url: URL?) {
    let address = url?.absoluteString ?? ""
    if mayHandle(address.utf16.count) { onRefused(what, address.utf16.count > AppPage.longestAddress ? "" : address) }
  }

  fileprivate func received(_ message: WKScriptMessage) {
    let ours = message.body as? [String: Any], name = ours?["page"] as? String
    // Without its first word a page would never be heard, so that one is only counted.
    guard mayHandle((message.body as? NSString)?.length ?? 0) || name != nil, !isClosed else { return }
    // Our half runs only in the app's own page. Should that ever change, nothing else gets through here.
    guard message.frameInfo.isMainFrame, message.frameInfo.securityOrigin.protocol == AppAddress.scheme,
          message.frameInfo.securityOrigin.host == address.id else { return }
    if let ours {
      if ours["flood"] != nil { return stop(.flood) }
      guard let name else { return onRefused(.message, "") }
      listener = name
      start = AppPage.nextStart()
      onReady()
      onCanGoBack(webView.canGoBack)
    } else if listener != nil, let text = message.body as? String, !text.isEmpty {
      onMessage(text)
    }
  }
}

/// WebKit keeps its message handler for good, so it must not hold the page.
private final class Messages: NSObject, WKScriptMessageHandler {
  private weak var page: AppPage?
  init(_ page: AppPage) { self.page = page }
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) { page?.received(message) }
}

extension AppPage: WKNavigationDelegate {
  func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
    let url = action.request.url
    if action.shouldPerformDownload {
      refuse(.download, url)
    } else if action.targetFrame == nil && address.owns(url) {
      // A link to the app's own page that asks for a new window opens in this one, as on Android.
      webView.load(action.request)
    } else if address.owns(url) || action.targetFrame?.isMainFrame == false && url?.scheme == "about" {
      return decisionHandler(.allow)
    } else {
      refuse(.navigation, url)
    }
    decisionHandler(.cancel)
  }

  func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
    if response.canShowMIMEType { return decisionHandler(.allow) }
    refuse(.download, response.response.url)
    decisionHandler(.cancel)
  }

  // The page before this one has gone. The new one says hello next.
  func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) { listener = nil }

  func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { stop(.crashed) }
}

/// alert, confirm and prompt are left out on purpose: WebKit then answers them with "no",
/// and an app cannot put up a window that looks like Kami's own.
extension AppPage: WKUIDelegate {
  func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? { nil }

  func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin, initiatedByFrame frame: WKFrameInfo, type: WKMediaCaptureType, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
    decisionHandler(.deny)
  }

  #if os(iOS)
  func webView(_ webView: WKWebView, requestDeviceOrientationAndMotionPermissionFor origin: WKSecurityOrigin, initiatedByFrame frame: WKFrameInfo, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
    decisionHandler(.deny)
  }
  #endif
}
