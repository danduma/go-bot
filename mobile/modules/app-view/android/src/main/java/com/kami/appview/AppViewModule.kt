package com.kami.appview

import android.content.Context
import android.net.Uri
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
    }.runOnQueue(Queues.MAIN)
    View(AppView::class) {
      Events("onMessage", "onRefused", "onCanGoBack", "onStopped")
      Prop("appId") { view: AppView, value: String -> view.wanted = view.wanted.copy(appId = value) }
      Prop("folder") { view: AppView, value: String -> view.wanted = view.wanted.copy(folder = value) }
      Prop("allowed") { view: AppView, value: List<String> -> view.wanted = view.wanted.copy(allowed = value) }
      Prop("startScript") { view: AppView, value: String -> view.startScript = value }
      OnViewDidUpdateProps { view: AppView -> view.show() }
      OnViewDestroys { view: AppView -> view.close() }
      AsyncFunction("postMessage") { view: AppView, text: String -> view.page?.post(text) ?: false }
      AsyncFunction("goBack") { view: AppView -> view.page?.goBack() ?: false }
      AsyncFunction("reload") { view: AppView -> view.show(again = true) }
    }
  }
}

class AppView(context: Context, appContext: AppContext) : ExpoView(context, appContext), AppPage.Events {
  data class Wanted(val appId: String = "", val folder: String = "", val allowed: List<String> = emptyList())

  var wanted = Wanted()
  // Not part of what is wanted: a new theme changes this script, and must not restart a running app.
  var startScript = ""
  private var shown: Wanted? = null
  var page: AppPage? = null
    private set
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
    val address = AppAddress.of(wanted.appId, wanted.allowed) ?: return stopped("invalid")
    if (AppFiles(folder).find("/") == null) return stopped("missing")
    if (!AppPage.isSupported()) return stopped("unsupported")
    val page = AppPage(context, address, folder, startScript, this)
    addView(page.webView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
    this.page = page
  }

  fun close() {
    val old = page ?: return
    page = null
    removeView(old.webView)
    old.close()
    canGoBack(false)
  }

  private fun stopped(reason: String) { onStopped(mapOf("reason" to reason)) }
  override fun message(text: String) { onMessage(mapOf("data" to text)) }
  override fun refused(what: String, url: String) { onRefused(mapOf("what" to what, "url" to url)) }
  override fun canGoBack(value: Boolean) { onCanGoBack(mapOf("canGoBack" to value)) }
  // A web view whose process is gone cannot be used again.
  override fun crashed() { post { close() }; stopped("crashed") }
}
