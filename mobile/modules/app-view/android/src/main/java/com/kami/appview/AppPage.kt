package com.kami.appview

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Color
import android.webkit.JsPromptResult
import android.webkit.JsResult
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.JavaScriptReplyProxy
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.File
import java.io.FileInputStream

/** One running app: a web view that can load the app's own files and nothing else. */
@SuppressLint("SetJavaScriptEnabled")
class AppPage(context: Context, private val address: AppAddress, folder: File, startScript: String, private val events: Events) {
  interface Events {
    fun message(text: String)
    fun refused(what: String, url: String)
    fun canGoBack(value: Boolean)
    fun crashed()
  }

  val webView = WebView(context)
  private val files = AppFiles(folder)
  private var page: JavaScriptReplyProxy? = null
  private var couldGoBack = false

  init {
    // A profile is a store of its own. Android's other way to delete one origin's data leaves localStorage behind.
    WebViewCompat.setProfile(webView, address.id)
    webView.setBackgroundColor(Color.TRANSPARENT)
    webView.settings.apply {
      javaScriptEnabled = true
      domStorageEnabled = true
      allowFileAccess = false
      allowContentAccess = false
      setGeolocationEnabled(false)
      // A second lock behind the page policy. The app's own files do not count as network.
      blockNetworkLoads = !address.reachesOutside
      // Off, so that window.open and target="_blank" come to shouldOverrideUrlLoading as well.
      setSupportMultipleWindows(false)
    }
    webView.webViewClient = Client()
    webView.webChromeClient = Chrome()
    webView.setDownloadListener { url, _, _, _, _ -> events.refused("download", url) }
    // Unlike addJavascriptInterface, this tells which frame is speaking and reaches this origin only.
    WebViewCompat.addWebMessageListener(webView, CHANNEL, setOf(address.origin)) { _, message, _, isMainFrame, reply ->
      val text = message.data
      if (isMainFrame && text != null) when {
        // An empty message says the page can now be spoken to; it is not passed on.
        text.isEmpty() -> page = reply
        text.length > LONGEST_MESSAGE -> events.refused("message", "")
        else -> events.message(text)
      }
    }
    // No web view setting turns WebRTC off, and the page policy does not reach it. A page can
    // still get at it through a frame: see "What the trial found" in docs/kami-apps-plan.md.
    WebViewCompat.addDocumentStartJavaScript(webView, "delete window.RTCPeerConnection; delete window.webkitRTCPeerConnection", setOf("*"))
    val hello = "if (window === top) { $CHANNEL.postMessage('');\n$startScript\n}"
    WebViewCompat.addDocumentStartJavaScript(webView, hello, setOf(address.origin))
    webView.loadUrl(address.home)
  }

  /** False if the page is not there to hear it. */
  fun post(text: String): Boolean {
    val page = page ?: return false
    page.postMessage(text)
    return true
  }

  fun goBack(): Boolean {
    if (!webView.canGoBack()) return false
    webView.goBack()
    return true
  }

  fun close() {
    page = null
    webView.stopLoading()
    webView.destroy()
  }

  private fun answer(request: WebResourceRequest): WebResourceResponse {
    val path = request.url.encodedPath ?: ""
    val file = if (request.method == "GET" || request.method == "HEAD") files.find(path) else null
    if (file == null) return refusal(404, "Not Found")
    val size = file.length()
    val headers = mutableMapOf(
      "Content-Security-Policy" to address.policy, "X-Content-Type-Options" to "nosniff",
      "Referrer-Policy" to "no-referrer", "Cache-Control" to "no-cache", "Accept-Ranges" to "bytes",
    )
    val type = AppFiles.type(file.name)
    val mime = type.substringBefore(';')
    val charset = type.substringAfter("charset=", "").ifEmpty { null }
    return when (val range = AppFiles.range(request.requestHeaders.entries.find { it.key.equals("Range", true) }?.value, size)) {
      AppFiles.Range.Whole -> WebResourceResponse(mime, charset, 200, "OK", headers, FileInputStream(file))
      AppFiles.Range.Impossible -> refusal(416, "Range Not Satisfiable", mapOf("Content-Range" to "bytes */$size"))
      is AppFiles.Range.Part -> {
        headers["Content-Range"] = "bytes ${range.from}-${range.to}/$size"
        // From the start of the file: WebView reads the Range header too and skips to the place
        // itself. It does not stop at the end of the range, so the stream has to.
        WebResourceResponse(mime, charset, 206, "Partial Content", headers, FirstBytes(FileInputStream(file), range.to + 1))
      }
    }
  }

  private fun refusal(status: Int, reason: String, more: Map<String, String> = emptyMap()) =
    WebResourceResponse("text/plain", "utf-8", status, reason, mapOf("Content-Security-Policy" to address.policy) + more, "".byteInputStream())

  private inner class Client : WebViewClient() {
    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
      val url = request.url.toString()
      return when {
        address.owns(url) -> answer(request)
        !request.isForMainFrame && address.allows(url) -> null
        else -> refusal(403, "Forbidden")
      }
    }

    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
      val url = request.url.toString()
      if (address.owns(url)) return false
      events.refused("navigation", url)
      return true
    }

    override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) {
      if (view.canGoBack() == couldGoBack) return
      couldGoBack = !couldGoBack
      events.canGoBack(couldGoBack)
    }

    // Without this answer Android closes all of Kami when a page runs out of memory.
    override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
      page = null
      events.crashed()
      return true
    }
  }

  /** Answers "no" to alert, confirm and prompt, so an app cannot put up a window that looks like Kami's own. */
  private inner class Chrome : WebChromeClient() {
    override fun onJsAlert(view: WebView, url: String, message: String, result: JsResult) = true.also { result.cancel() }
    override fun onJsConfirm(view: WebView, url: String, message: String, result: JsResult) = true.also { result.cancel() }
    override fun onJsPrompt(view: WebView, url: String, message: String, default: String?, result: JsPromptResult) = true.also { result.cancel() }
    // Here "no" would mean staying, and hold on to a page Kami is closing.
    override fun onJsBeforeUnload(view: WebView, url: String, message: String, result: JsResult) = true.also { result.confirm() }
  }

  companion object {
    /** Longer messages are refused. Files and photos have their own way in. */
    const val LONGEST_MESSAGE = 3 * 1024 * 1024
    private const val CHANNEL = "kamiNative"

    /** False if Android's WebView is too old. It is updated from the Play Store, apart from Android itself. */
    fun isSupported() = listOf(WebViewFeature.WEB_MESSAGE_LISTENER, WebViewFeature.DOCUMENT_START_SCRIPT, WebViewFeature.MULTI_PROFILE)
      .all { WebViewFeature.isFeatureSupported(it) }

    /** Deletes what an app kept in the web view. Fails while the app is still open. */
    fun deleteData(address: AppAddress) { ProfileStore.getInstance().deleteProfile(address.id) }
  }
}
