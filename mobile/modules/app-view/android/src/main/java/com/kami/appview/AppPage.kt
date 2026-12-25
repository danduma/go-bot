package com.kami.appview

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.Color
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.webkit.JavascriptInterface
import android.webkit.JsPromptResult
import android.webkit.JsResult
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.webkit.ProfileStore
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.util.UUID
import org.json.JSONObject

/** One running app: a web view that can load the app's own files and nothing else. */
@SuppressLint("SetJavaScriptEnabled")
class AppPage(context: Context, val address: AppAddress, folder: File, startScript: String, private val events: Events) {
  interface Events {
    fun ready(page: AppPage)
    fun message(page: AppPage, text: String)
    fun refused(page: AppPage, what: String, url: String)
    fun canGoBack(page: AppPage, value: Boolean)
    /** The page has crashed or sent too much. It must be closed. Never called from inside a call to the web view. */
    fun stopped(page: AppPage, reason: String)
  }

  /** A new number for each page that loads. What was said to or by an earlier page can be told by it. */
  var start = ++starts
    private set
  val webView = WebView(context)
  private val files = AppFiles(folder)
  // Tells what the app's own page says from what its frames say, which have the same way to us. The page's own
  // code should not find it, but nothing rests on that: a frame with the key can only say what the page can say
  // itself, and all limits count for the whole web view.
  private val key = UUID.randomUUID().toString()
  // The names of the loaded page and of the one before it, whose last words may still be on their way.
  private var page: String? = null
  private var gone: String? = null
  private val main = Handler(Looper.getMainLooper())
  private val allowance = MessageAllowance(now())
  @Volatile private var isStopped = false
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
    webView.setDownloadListener { url, _, _, _, _ -> refuse("download", url) }
    webView.addJavascriptInterface(Bridge(), BRIDGE)
    // No web view setting turns WebRTC off, and the page policy does not reach it. A page can
    // still get at it through a frame: see "What the trial found" in docs/kami-apps-plan.md.
    WebViewCompat.addDocumentStartJavaScript(webView, "delete window.RTCPeerConnection; delete window.webkitRTCPeerConnection", setOf("*"))
    for (source in listOf(channelScript(), startScript)) {
      WebViewCompat.addDocumentStartJavaScript(webView, "if (window === top) (() => {\n$source\n})()", setOf(address.origin))
    }
    open += this
    setTimers(webView)
    webView.loadUrl(address.home)
  }

  /**
   * Each loaded page has a name, so that text meant for the page before it is not given to it.
   *
   * It runs before the page and later uses nothing the page can replace. Strict, or the page could get these
   * functions from the stack of an error. The key is in no function's source.
   */
  private fun channelScript() = """
    'use strict'
    const key = '$key', bridge = window.$BRIDGE, page = crypto.randomUUID()
    const send = (kind, text) => bridge.send(key, page, kind, text)
    delete window.$BRIDGE
    const channel = {
      onmessage: null,
      postMessage(text) {
        // The page's own code may run here, to turn an object into text.
        const plain = `${'$'}{text}`
        return plain.length > $LONGEST_MESSAGE ? send('long', '') : send('text', plain)
      },
    }
    Object.defineProperty(channel, 'page', { value: page })
    Object.defineProperty(window, '$CHANNEL', { value: channel })
    send('hello', '')
  """

  /**
   * What the page calls, on a thread of its own. The page waits until a call returns, so a flood is counted
   * as it comes. With addWebMessageListener messages pile up in Kami's memory first, and two million close it.
   * Frames can call this too, and what they send counts as well. Android has copied the text into Kami's memory
   * before this runs, so a message of hundreds of MB from a frame closes Kami.
   *
   * True if the message is on its way to Kami. If not, the page can send it again later, unless it is too long.
   */
  private inner class Bridge {
    @JavascriptInterface
    fun send(key: String?, page: String?, kind: String?, text: String?): Boolean {
      val isLong = kind == "long" || (text?.length ?: 0) > LONGEST_MESSAGE
      val mayCome = mayHandle(if (isLong) 0 else text?.length ?: 0)
      if (isStopped || key != this@AppPage.key || page == null || text == null) return false
      // Without its first word a page would never be heard, so that one is only counted.
      if (!mayCome && kind != "hello") return false
      main.post { if (isLong) received(page, "long", "") else received(page, kind, text) }
      return !isLong
    }
  }

  private fun received(from: String, kind: String?, text: String) {
    if (isStopped || from == gone) return
    if (kind == "hello") {
      gone = page
      page = from
      start = ++starts
      events.ready(this)
      events.canGoBack(this, webView.canGoBack())
    } else if (from == page) {
      if (kind == "long") events.refused(this, "message", "") else if (text.isNotEmpty()) events.message(this, text)
    }
  }

  /** False if this is too much for now, or the page has stopped. Stops it if it goes far beyond what it may send. */
  @Synchronized private fun mayHandle(length: Int): Boolean {
    if (isStopped) return false
    val answer = allowance.take(length, now())
    if (answer == MessageAllowance.Answer.FLOOD) stop("flood")
    return answer == MessageAllowance.Answer.YES
  }

  private fun refuse(what: String, url: String) {
    if (mayHandle(url.length)) events.refused(this, what, if (url.length > LONGEST_ADDRESS) "" else url)
  }

  private fun stop(reason: String) {
    if (isStopped) return
    isStopped = true
    // A web view cannot be destroyed while it is calling us.
    main.postAtFrontOfQueue { events.stopped(this, reason) }
  }

  /** False if that page is not there to hear it. */
  fun post(text: String, start: Int): Boolean {
    if (isStopped || page == null || start != this.start || isPaused) return false
    // The page may be replaced while this is on its way, so its name is checked again on arrival.
    webView.evaluateJavascript("if (window.$CHANNEL?.page === '$page') $CHANNEL.onmessage?.({ data: ${JSONObject.quote(text)} })", null)
    return true
  }

  /**
   * Silences the page and stops drawing. Timers stop once every open app is paused, because Android can
   * only stop them for all web views together. Until then the page's timers run about once a second.
   */
  var isPaused = false
    set(value) {
      if (field == value) return
      field = value
      if (value) webView.onPause() else webView.onResume()
      WebViewCompat.setAudioMuted(webView, value)
      setTimers(webView)
    }

  fun goBack(): Boolean {
    if (!webView.canGoBack()) return false
    webView.goBack()
    return true
  }

  fun close() {
    isStopped = true
    page = null
    open -= this
    setTimers(webView)
    webView.stopLoading()
    webView.destroy()
  }

  private fun answer(request: WebResourceRequest): WebResourceResponse {
    val path = request.url.encodedPath ?: ""
    val isHead = request.method == "HEAD"
    val file = if (request.method == "GET" || isHead) files.find(path) else null
    // Null also if the file has gone since: an exception here would close Kami.
    val stream = try { file?.let(::FileInputStream) } catch (_: IOException) { null }
    if (file == null || stream == null) return refusal(404, "Not Found")
    val size = file.length()
    val headers = mutableMapOf(
      "Content-Security-Policy" to address.policy, "X-Content-Type-Options" to "nosniff",
      "Referrer-Policy" to "no-referrer", "Cache-Control" to "no-cache", "Accept-Ranges" to "bytes",
    )
    val type = AppFiles.type(file.name)
    val mime = type.substringBefore(';')
    val charset = type.substringAfter("charset=", "").ifEmpty { null }
    if (isHead) {
      stream.close()
      return WebResourceResponse(mime, charset, 200, "OK", headers, NoBytes(size))
    }
    return when (val range = AppFiles.range(request.requestHeaders.entries.find { it.key.equals("Range", true) }?.value, size)) {
      AppFiles.Range.Whole -> WebResourceResponse(mime, charset, 200, "OK", headers, stream)
      AppFiles.Range.Impossible -> {
        stream.close()
        refusal(416, "Range Not Satisfiable", mapOf("Content-Range" to "bytes */$size"))
      }
      is AppFiles.Range.Part -> {
        headers["Content-Range"] = "bytes ${range.from}-${range.to}/$size"
        // From the start of the file: WebView reads the Range header too and skips to the place
        // itself. It does not stop at the end of the range, so the stream has to.
        WebResourceResponse(mime, charset, 206, "Partial Content", headers, FirstBytes(stream, range.to + 1))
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
      refuse("navigation", url)
      return true
    }

    override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) {
      if (isStopped || view.canGoBack() == couldGoBack) return
      couldGoBack = !couldGoBack
      events.canGoBack(this@AppPage, couldGoBack)
    }

    // Without this answer Android closes all of Kami when a page runs out of memory.
    override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
      stop("crashed")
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
    /** Longer messages are refused. Kept the same as in AppPage.swift. */
    const val LONGEST_MESSAGE = 3 * 1024 * 1024
    /** The app chooses the address in a refusal, and it goes to Kami's own code. */
    const val LONGEST_ADDRESS = 8 * 1024
    private const val CHANNEL = "kamiNative"
    private const val BRIDGE = "kamiBridge"
    // One count for all apps, so that no two pages ever have the same number.
    private var starts = 0
    private val open = mutableSetOf<AppPage>()
    private fun now() = SystemClock.uptimeMillis() / 1000.0

    private fun setTimers(anyWebView: WebView) {
      if (open.isNotEmpty() && open.all { it.isPaused }) anyWebView.pauseTimers() else anyWebView.resumeTimers()
    }

    /** False if Android's WebView is too old. It is updated from the Play Store, apart from Android itself. */
    fun isSupported() = listOf(WebViewFeature.DOCUMENT_START_SCRIPT, WebViewFeature.MULTI_PROFILE, WebViewFeature.MUTE_AUDIO)
      .all { WebViewFeature.isFeatureSupported(it) }

    /** Deletes what an app kept in the web view. Fails while the app is still open. */
    fun deleteData(address: AppAddress) { ProfileStore.getInstance().deleteProfile(address.id) }
  }
}
