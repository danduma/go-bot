import ExpoModulesCore
import WebKit

public final class AppViewModule: Module {
  public func definition() -> ModuleDefinition {
    Name("KamiAppView")
    View(AppView.self) {
      Events("onMessage", "onRefused", "onCanGoBack", "onStopped")
      Prop("appId") { (view: AppView, value: String) in view.wanted.appId = value }
      Prop("folder") { (view: AppView, value: String) in view.wanted.folder = value }
      Prop("allowed") { (view: AppView, value: [String]) in view.wanted.allowed = value }
      Prop("startScript") { (view: AppView, value: String) in view.startScript = value }
      OnViewDidUpdateProps { view in view.show() }
      AsyncFunction("postMessage") { (view: AppView, text: String) in MainActor.assumeIsolated { view.page?.post(text) ?? false } }.runOnQueue(.main)
      AsyncFunction("goBack") { (view: AppView) in MainActor.assumeIsolated { view.page?.goBack() ?? false } }.runOnQueue(.main)
      AsyncFunction("reload") { (view: AppView) in MainActor.assumeIsolated { view.show(again: true) } }.runOnQueue(.main)
    }
  }
}

final class AppView: ExpoView {
  struct Wanted: Equatable {
    var appId = "", folder = "", allowed: [String] = []
  }
  var wanted = Wanted()
  // Not part of what is wanted: a new theme changes this script, and must not restart a running app.
  var startScript = ""
  private var shown: Wanted?
  private(set) var page: AppPage?
  private let onMessage = EventDispatcher(), onRefused = EventDispatcher()
  private let onCanGoBack = EventDispatcher(), onStopped = EventDispatcher()

  /// A web view's address and rules are fixed when it is made, so any change makes a new one.
  func show(again: Bool = false) {
    if !again && shown == wanted { return }
    shown = wanted
    if let page {
      page.close()
      page.webView.removeFromSuperview()
      onCanGoBack(["canGoBack": false])
    }
    page = nil
    let folder = URL(string: wanted.folder).flatMap { $0.isFileURL ? $0.path : nil } ?? wanted.folder
    guard let address = AppAddress(id: wanted.appId, allowed: wanted.allowed) else { return onStopped(["reason": "invalid"]) }
    guard let page = AppPage(address: address, folder: folder, startScript: startScript) else { return onStopped(["reason": "missing"]) }
    page.onMessage = { [weak self] in self?.onMessage(["data": $0]) }
    page.onRefused = { [weak self] in self?.onRefused(["what": $0.rawValue, "url": $1?.absoluteString ?? ""]) }
    page.onCanGoBack = { [weak self] in self?.onCanGoBack(["canGoBack": $0]) }
    page.onCrashed = { [weak self] in self?.onStopped(["reason": "crashed"]) }
    // Kami's own background shows until the app has drawn something: no white flash in the dark.
    if wanted.appId != "vb" { page.webView.isOpaque = false
    page.webView.backgroundColor = .clear }
    page.webView.scrollView.contentInsetAdjustmentBehavior = .never
    page.webView.frame = bounds
    page.webView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    addSubview(page.webView)
    if wanted.appId == "va" { page.webView.allowsBackForwardNavigationGestures = false; DispatchQueue.main.asyncAfter(deadline: .now() + 3) { page.webView.allowsBackForwardNavigationGestures = true } }
    if wanted.appId == "vc" { DispatchQueue.main.asyncAfter(deadline: .now() + 3) { var v: UIView? = self; while let x = v { for g in x.gestureRecognizers ?? [] { NSLog("KAMIG %@ %@", String(describing: type(of: x)), String(describing: type(of: g))); if x !== page.webView { g.isEnabled = false } }; v = x.superview }
      for g in page.webView.gestureRecognizers ?? [] { NSLog("KAMIG web %@", String(describing: g)) } } }
    self.page = page
  }
}
