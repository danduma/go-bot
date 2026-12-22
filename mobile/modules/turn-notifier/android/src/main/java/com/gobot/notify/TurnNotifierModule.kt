package com.gobot.notify

import android.content.Context
import android.content.Intent
import android.os.Build
import expo.modules.kotlin.modules.Module
import expo.modules.kotlin.modules.ModuleDefinition

class TurnNotifierModule : Module() {
  private var opened: String? = null
  private val context: Context get() = requireNotNull(appContext.reactContext)

  override fun definition() = ModuleDefinition {
    Name("GoBotTurnNotifier")
    // Returns false when Android refuses to start work from the background.
    Function("working") { title: String, text: String ->
      try {
        val intent = Intent(context, WorkService::class.java).putExtra("title", title).putExtra("text", text)
        if (Build.VERSION.SDK_INT >= 26) context.startForegroundService(intent) else context.startService(intent)
        true
      } catch (_: IllegalStateException) { false }
    }
    Function("show") { key: String, title: String, text: String -> Notifications.reply(context, key, title, text) }
    Function("clear") { Notifications.clearReplies(context) }
    // Messages Go Bot sends on its own are looked up while the app is closed.
    Function("watch") { server: String, account: String -> NoticeWorker.watch(context, server, account) }
    Function("noticed") { seq: Double -> NoticeWorker.remember(context, seq.toLong()) }
    Function("stopWatching") { NoticeWorker.stop(context) }
    // The conversation whose notification opened the app, reported once.
    Function("takeOpened") {
      val intent = appContext.currentActivity?.intent
      val key = opened ?: intent?.getStringExtra(Notifications.EXTRA)
      opened = null
      intent?.removeExtra(Notifications.EXTRA)
      key
    }
    OnNewIntent { intent -> intent.getStringExtra(Notifications.EXTRA)?.let { opened = it } }
  }
}
