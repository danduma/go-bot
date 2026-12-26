package com.kami.notify

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle

internal object Notifications {
  const val WORK_ID = 4101
  const val EXTRA = "com.kami.notify.key"
  private const val MESSAGES = "com.kami.notify.messages"
  private const val IDS = "com.kami.notify.ids"
  private const val WORK = "work"
  private const val REPLIES = "replies"

  fun manager(context: Context) = context.getSystemService(NotificationManager::class.java)!!

  private fun builder(context: Context, channel: String, importance: Int, title: String, text: String, key: String?, message: String? = null): Notification.Builder {
    if (Build.VERSION.SDK_INT >= 26) manager(context).createNotificationChannel(NotificationChannel(channel, if (channel == WORK) "Working" else "Replies", importance))
    val launch = context.packageManager.getLaunchIntentForPackage(context.packageName)!!
      .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
    // A chat keeps one notification, so only what a tap opens names the message.
    if (key != null) launch.putExtra(EXTRA, if (message == null) key else "$key#$message")
    val tap = PendingIntent.getActivity(context, key.hashCode(), launch, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    @Suppress("DEPRECATION")
    val next = if (Build.VERSION.SDK_INT >= 26) Notification.Builder(context, channel) else Notification.Builder(context)
    return next.setSmallIcon(R.drawable.kami_notification).setContentTitle(title).setContentText(text).setContentIntent(tap)
  }

  fun working(context: Context, title: String, text: String): Notification =
    builder(context, WORK, NotificationManager.IMPORTANCE_LOW, title, text, null).setOngoing(true).build()

  fun reply(context: Context, key: String, title: String, text: String) {
    val notification = builder(context, REPLIES, NotificationManager.IMPORTANCE_HIGH, title, text, key)
      .setStyle(Notification.BigTextStyle().bigText(text)).setAutoCancel(true).build()
    manager(context).notify(key, 1, notification)
  }

  /** Adds messages to the ones this chat still shows. `ids` are the chat messages they announce,
   *  and `newest` is the one a tap leads to, as `id#seq`, if the last one is about a chat message. */
  fun missed(context: Context, session: String, title: String, texts: List<String>, ids: List<String>, newest: String?) {
    val key = "chat:$session"
    val shown = manager(context).activeNotifications.firstOrNull { it.tag == key && it.id == 1 }?.notification?.extras
    val messages = ArrayList((shown?.getStringArrayList(MESSAGES).orEmpty() + texts).takeLast(10))
    val announced = ArrayList((shown?.getStringArrayList(IDS).orEmpty() + ids).distinct().takeLast(10))
    val notification = builder(context, REPLIES, NotificationManager.IMPORTANCE_HIGH, title, messages.last(), key, newest)
      .setStyle(Notification.BigTextStyle().bigText(messages.joinToString("\n\n"))).setNumber(messages.size)
      .addExtras(Bundle().apply { putStringArrayList(MESSAGES, messages); putStringArrayList(IDS, announced) })
      .setDeleteIntent(DismissReceiver.intent(context, session, announced)).setAutoCancel(true).build()
    manager(context).notify(key, 1, notification)
  }

  fun clearReplies(context: Context) {
    val manager = manager(context)
    manager.activeNotifications.filter { it.tag != null && it.id == 1 }.forEach { manager.cancel(it.tag, it.id) }
  }
}
