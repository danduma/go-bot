import WebKit

/// One running app: a web view that can load the app's own files and nothing else.
/// It has no part of Expo or UIKit's views in it, so the tests can run it on a Mac.
@MainActor
final class AppPage: NSObject {
  enum Refusal: String { case navigation, popup, download, message }

  /// Longer messages are refused. Files and photos have their own way in.
  static let longestMessage = 3 * 1024 * 1024
  private static let channel = "kamiNative"
  // An empty message says the page can now be spoken to; it is not passed on.
  private static let channelScript = """
    (() => {
      const native = window.webkit.messageHandlers.\(channel)
      const channel = { onmessage: null, postMessage(text) { native.postMessage(String(text)) } }
      Object.defineProperty(window, '\(channel)', { value: channel })
      native.postMessage('')
    })()
    """

  // No web view setting turns WebRTC off, and neither the policy nor the network rules reach it.
  // A frame still loading has its first moment before this runs: see "What the trial found" in docs/kami-apps-plan.md.
  private static let withoutWebRTC = "delete window.RTCPeerConnection; delete window.webkitRTCPeerConnection"

  let webView: WKWebView
  let address: AppAddress
  var onMessage: (String) -> Void = { _ in }
  var onRefused: (Refusal, URL?) -> Void = { _, _ in }
  var onCanGoBack: (Bool) -> Void = { _ in }
  var onCrashed: () -> Void = {}
  private(set) var isListening = false
  private var back: NSKeyValueObservation?

  /// Nil if the folder cannot be opened or has no index.html.
  init?(address: AppAddress, folder: String, startScript: String) {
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
    #if os(iOS)
    settings.allowsInlineMediaPlayback = true
    settings.dataDetectorTypes = []
    #endif
    webView = WKWebView(frame: .zero, configuration: settings)
    super.init()
    let scripts = settings.userContentController
    scripts.add(Messages(self), name: AppPage.channel)
    scripts.addUserScript(WKUserScript(source: AppPage.withoutWebRTC, injectionTime: .atDocumentStart, forMainFrameOnly: false))
    for source in [AppPage.channelScript, startScript] where !source.isEmpty {
      scripts.addUserScript(WKUserScript(source: source, injectionTime: .atDocumentStart, forMainFrameOnly: true))
    }
    webView.navigationDelegate = self
    webView.uiDelegate = self
    webView.allowsBackForwardNavigationGestures = true
    // A preview would load the outside page of a link that was only held down.
    webView.allowsLinkPreview = false
    back = webView.observe(\.canGoBack, options: [.new]) { [weak self] webView, _ in
      MainActor.assumeIsolated { self?.onCanGoBack(webView.canGoBack) }
    }
    // Nothing loads before the rules are in place.
    WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "kami-app-view", encodedContentRuleList: address.networkRules) { [weak self] rules, error in
      guard let self else { return }
      guard let rules else { NSLog("Kami app view: %@", String(describing: error)); return self.onCrashed() }
      scripts.add(rules)
      self.webView.load(URLRequest(url: address.home))
    }
  }

  /// False if the page is not there to hear it.
  func post(_ text: String) -> Bool {
    guard isListening else { return false }
    webView.callAsyncJavaScript("window.\(AppPage.channel).onmessage?.({ data })", arguments: ["data": text], in: nil, in: .page)
    return true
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
    webView.stopLoading()
    webView.configuration.userContentController.removeAllScriptMessageHandlers()
  }

  fileprivate func received(_ message: WKScriptMessage) {
    // The handler can be reached from every frame. Only the app's own page may use it.
    guard message.frameInfo.isMainFrame, message.frameInfo.securityOrigin.protocol == AppAddress.scheme,
          message.frameInfo.securityOrigin.host == address.id, let text = message.body as? String else { return }
    if text.isEmpty { isListening = true; return }
    if text.utf16.count > AppPage.longestMessage { return onRefused(.message, nil) }
    onMessage(text)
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
      onRefused(.download, url)
    } else if action.targetFrame == nil {
      onRefused(.popup, url)
    } else if address.owns(url) || action.targetFrame?.isMainFrame == false && url?.scheme == "about" {
      return decisionHandler(.allow)
    } else {
      onRefused(.navigation, url)
    }
    decisionHandler(.cancel)
  }

  func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
    if response.canShowMIMEType { return decisionHandler(.allow) }
    onRefused(.download, response.response.url)
    decisionHandler(.cancel)
  }

  func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
    isListening = false
    onCrashed()
  }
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
