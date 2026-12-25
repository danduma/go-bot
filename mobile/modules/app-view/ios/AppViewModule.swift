import ExpoModulesCore
import WebKit

public final class AppViewModule: Module {
  public func definition() -> ModuleDefinition {
    Name("KamiAppView")
    AsyncFunction("deleteData") { (appId: String) in
      guard let address = AppAddress(id: appId, allowed: []) else { throw CocoaError(.coderInvalidValue) }
      try await AppPage.deleteData(of: address)
      await MainActor.run { AppView.apps.allow(appId) }
    }
    View(AppView.self) {
      Events("onReady", "onMessage", "onRefused", "onCanGoBack", "onStopped")
      Prop("appId") { (view: AppView, value: String) in view.wanted.appId = value }
      Prop("folder") { (view: AppView, value: String) in view.wanted.folder = value }
      Prop("allowed") { (view: AppView, value: [String]) in view.wanted.allowed = value }
      Prop("lockdown") { (view: AppView, value: Bool) in view.wanted.lockdown = value }
      Prop("paused") { (view: AppView, value: Bool) in view.paused = value }
      Prop("startScript") { (view: AppView, value: String) in view.startScript = value }
      OnViewDidUpdateProps { (view: AppView) in view.show() }
      AsyncFunction("postMessage") { (view: AppView, appId: String, start: Int, text: String) in
        MainActor.assumeIsolated { view.page?.address.id == appId && view.page?.post(text, start: start) == true }
      }.runOnQueue(.main)
      AsyncFunction("goBack") { (view: AppView) in MainActor.assumeIsolated { view.page?.goBack() ?? false } }.runOnQueue(.main)
      AsyncFunction("reload") { (view: AppView) in MainActor.assumeIsolated { view.show(again: true) } }.runOnQueue(.main)
    }
  }
}

final class AppView: ExpoView {
  struct Wanted: Equatable {
    var appId = "", folder = "", allowed: [String] = [], lockdown = false
  }
  var wanted = Wanted()
  // Not part of what is wanted: a new theme changes this script, and must not restart a running app.
  var startScript = ""
  var paused = false { didSet { MainActor.assumeIsolated { page?.isPaused = paused; tellApps() } } }
  private var shown: Wanted?
  private(set) var page: AppPage?
  // One for all of Kami. The apps left open by the last run are read only once.
  // "Active" and not only "in the foreground": the person who swipes Kami away has the app switcher open first,
  // and that already makes Kami inactive. So it does not look like an app that closed Kami.
  static let apps: OpenApps = {
    let apps = OpenApps(folder: URL.applicationSupportDirectory.appendingPathComponent("open-apps"),
                        isInFront: UIApplication.shared.applicationState == .active)
    for (name, isInFront) in [(UIApplication.didBecomeActiveNotification, true), (UIApplication.willResignActiveNotification, false),
                              (UIApplication.willTerminateNotification, false)] {
      NotificationCenter.default.addObserver(forName: name, object: nil, queue: nil) { _ in apps.isInFront = isInFront }
    }
    return apps
  }()
  private let onReady = EventDispatcher(), onMessage = EventDispatcher(), onRefused = EventDispatcher()
  private let onCanGoBack = EventDispatcher(), onStopped = EventDispatcher()

  /// A web view's address and rules are fixed when it is made, so any change makes a new one.
  func show(again: Bool = false) {
    if !again && shown == wanted { return }
    shown = wanted
    leave()
    let folder = URL(string: wanted.folder).flatMap { $0.isFileURL ? $0.path : nil } ?? wanted.folder
    guard let address = AppAddress(id: wanted.appId, allowed: wanted.allowed) else { return onStopped(event(nil, ["reason": "invalid"])) }
    if again { AppView.apps.allow(address.id) }
    if !AppView.apps.mayOpen(address.id) { return onStopped(event(nil, ["reason": "closedKami"])) }
    guard let page = AppPage(address: address, folder: folder, startScript: startScript, lockdown: wanted.lockdown) else {
      return onStopped(event(nil, ["reason": "missing"]))
    }
    let tell = { [weak self, unowned page] (event: KeyPath<AppView, EventDispatcher>, more: [String: Any]) in
      if let self { self[keyPath: event](self.event(page, more)) }
    }
    page.onReady = { tell(\.onReady, [:]) }
    page.onMessage = { tell(\.onMessage, ["data": $0]) }
    page.onRefused = { tell(\.onRefused, ["what": $0.rawValue, "url": $1]) }
    page.onCanGoBack = { tell(\.onCanGoBack, ["canGoBack": $0]) }
    page.onStopped = { [weak self] in
      tell(\.onStopped, ["reason": $0.rawValue])
      // Only without its web view does what the page has already sent leave Kami's memory.
      self?.leave()
    }
    // Kami's own background shows until the app has drawn something: no white flash in the dark.
    page.webView.isOpaque = false
    page.webView.backgroundColor = .clear
    page.webView.scrollView.contentInsetAdjustmentBehavior = .never
    page.webView.frame = bounds
    page.webView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
    addSubview(page.webView)
    page.isPaused = paused
    self.page = page
    tellApps()
  }

  override func didMoveToWindow() {
    super.didMoveToWindow()
    tellApps()
  }

  private func tellApps() { AppView.apps.show(window != nil && !paused ? page?.address.id : nil, in: self) }

  private func leave() {
    guard let page else { return }
    page.close()
    self.page = nil
    tellApps()
  }

  deinit {
    MainActor.assumeIsolated { AppView.apps.show(nil, in: self) }
  }

  /// Every event says which app and which start of it is speaking: by the time it is read, another may be shown.
  /// An app that never started has the number 0.
  private func event(_ page: AppPage?, _ more: [String: Any] = [:]) -> [String: Any] {
    more.merging(["appId": page?.address.id ?? wanted.appId, "start": page?.start ?? 0]) { $1 }
  }
}
