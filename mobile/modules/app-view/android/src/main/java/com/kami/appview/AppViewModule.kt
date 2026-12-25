package com.kami.appview

import android.content.Context
import android.net.Uri
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import expo.modules.kotlin.AppContext
import expo.modules.kotlin.functions.Queues
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition
import expo.modules.kotlin.viewevent.EventDispatcher
import expo.modules.kotlin.views.ExpoView
import java.io.File

class AppViewModule : Module() {
  override fun definition() = ModuleDefinition {
    Name("KamiAppView")
    AsyncFunction("deleteData") { appId: String ->
      AppPage.deleteData(requireNotNull(AppAddress.of(appId, emptyList())) { "Not an app ID" })
      appContext.openApps().allow(appId)
    }.runOnQueue(Queues.MAIN)
    OnActivityEntersBackground { openApps?.isInFront = false }
    OnActivityEntersForeground { openApps?.isInFront = true }
    View(AppView::class) {
      Events("onReady", "onMessage", "onRefused", "onCanGoBack", "onStopped")
      Prop("appId") { view: AppView, value: String -> view.wanted = view.wanted.copy(appId = value) }
      Prop("folder") { view: AppView, value: String -> view.wanted = view.wanted.copy(folder = value) }
      Prop("allowed") { view: AppView, value: List<String> -> view.wanted = view.wanted.copy(allowed = value) }
      // Apple's Lockdown Mode. Android has nothing like it for one page.
      Prop("lockdown") { _: AppView, _: Boolean -> }
      Prop("paused") { view: AppView, value: Boolean -> view.paused = value }
      Prop("startScript") { view: AppView, value: String -> view.startScript = value }
      OnViewDidUpdateProps { view: AppView -> view.show() }
      OnViewDestroys { view: AppView -> view.close() }
      AsyncFunction("postMessage") { view: AppView, appId: String, start: Int, text: String ->
        view.page?.let { it.address.id == appId && it.post(text, start) } ?: false
      }
      AsyncFunction("goBack") { view: AppView -> view.page?.goBack() ?: false }
      AsyncFunction("reload") { view: AppView -> view.show(again = true) }
    }
  }
}

// One for all of Kami, made when first needed. The apps left open by the last run are read only once.
private var openApps: OpenApps? = null

private fun AppContext.openApps() = openApps ?: run {
  val isInFront = (currentActivity as? LifecycleOwner)?.lifecycle?.currentState?.isAtLeast(Lifecycle.State.RESUMED) == true
  val apps = OpenApps(File(requireNotNull(reactContext).noBackupFilesDir, "open-apps"), isInFront)
  val next = Thread.getDefaultUncaughtExceptionHandler()
  Thread.setDefaultUncaughtExceptionHandler { thread, error ->
    // Nothing more than this: there may be no memory left.
    apps.isEnding = true
    next?.uncaughtException(thread, error)
  }
  openApps = apps
  apps
}

class AppView(context: Context, appContext: AppContext) : ExpoView(context, appContext), AppPage.Events {
  data class Wanted(val appId: String = "", val folder: String = "", val allowed: List<String> = emptyList())

  var wanted = Wanted()
  // Not part of what is wanted: a new theme changes this script, and must not restart a running app.
  var startScript = ""
  var paused = false
    set(value) {
      field = value
      page?.isPaused = value
      tellApps()
    }
  private val apps = appContext.openApps()
  private var isOnScreen = false
  private var shown: Wanted? = null
  var page: AppPage? = null
    private set
  private val onReady by EventDispatcher()
  private val onMessage by EventDispatcher()
  private val onRefused by EventDispatcher()
  private val onCanGoBack by EventDispatcher()
  private val onStopped by EventDispatcher()

  // React Native does not lay out a child it did not make.
  override val shouldUseAndroidLayout = true

  /** A web view's address and rules are fixed when it is made, so any change makes a new one. */
  fun show(again: Boolean = false) {
    if (!again && shown == wanted) return
    shown = wanted
    close()
    val folder = File(if (wanted.folder.startsWith("file:")) Uri.parse(wanted.folder).path ?: "" else wanted.folder)
    val address = AppAddress.of(wanted.appId, wanted.allowed) ?: return notStarted("invalid")
    if (AppFiles(folder).find("/") == null) return notStarted("missing")
    if (!AppPage.isSupported()) return notStarted("unsupported")
    if (again) apps.allow(address.id)
    if (!apps.mayOpen(address.id)) return notStarted("closedKami")
    val page = AppPage(context, address, folder, startScript, this)
    addView(page.webView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    page.isPaused = paused
    this.page = page
    tellApps()
  }

  override fun onVisibilityAggregated(isVisible: Boolean) {
    super.onVisibilityAggregated(isVisible)
    isOnScreen = isVisible
    tellApps()
  }

  private fun tellApps() = apps.show(if (isOnScreen && !paused) page?.address?.id else null, this)

  fun close() {
    val old = page ?: return
    page = null
    removeView(old.webView)
    old.close()
    tellApps()
  }

  /**
   * Every event says which app and which start of it is speaking: by the time it is read, another may
   * be shown. An app that never started has the number 0.
   */
  private fun event(page: AppPage?, vararg more: Pair<String, Any>) =
    mapOf("appId" to (page?.address?.id ?: wanted.appId), "start" to (page?.start ?: 0), *more)

  private fun notStarted(reason: String) { onStopped(event(null, "reason" to reason)) }
  override fun ready(page: AppPage) { onReady(event(page)) }
  override fun message(page: AppPage, text: String) { onMessage(event(page, "data" to text)) }
  override fun refused(page: AppPage, what: String, url: String) { onRefused(event(page, "what" to what, "url" to url)) }
  override fun canGoBack(page: AppPage, value: Boolean) { onCanGoBack(event(page, "canGoBack" to value)) }

  override fun stopped(page: AppPage, reason: String) {
    // The app may have been started again in the meantime. That page has nothing to do with this one's end.
    if (page !== this.page) return
    close()
    onStopped(event(page, "reason" to reason))
  }
}
