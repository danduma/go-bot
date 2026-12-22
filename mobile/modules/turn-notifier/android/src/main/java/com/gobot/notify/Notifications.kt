package com.gobot.notify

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
  const val EXTRA = "com.gobot.notify.key"
  private const val MESSAGES = "com.gobot.notify.messages"
  private const val WORK = "work"
  private const val REPLIES = "replies"

  fun manager(context: Context) = context.getSystemService(NotificationManager::class.java)!!

  private fun builder(context: Context, channel: String, importance: Int, title: String, text: String, key: String?): Notification.Builder {
    if (Build.VERSION.SDK_INT >= 26) manager(context).createNotificationChannel(NotificationChannel(channel, if (channel == WORK) "Working" else "Replies", importance))
    val launch = context.packageManager.getLaunchIntentForPackage(context.packageName)!!
      .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
    if (key != null) launch.putExtra(EXTRA, key)
    val tap = PendingIntent.getActivity(context, key.hashCode(), launch, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    @Suppress("DEPRECATION")
    val next = if (Build.VERSION.SDK_INT >= 26) Notification.Builder(context, channel) else Notification.Builder(context)
    return next.setSmallIcon(R.drawable.gobot_notification).setContentTitle(title).setContentText(text).setContentIntent(tap)
  }

  fun working(context: Context, title: String, text: String): Notification =
    builder(context, WORK, NotificationManager.IMPORTANCE_LOW, title, text, null).setOngoing(true).build()

  fun reply(context: Context, key: String, title: String, text: String) {
    val notification = builder(context, REPLIES, NotificationManager.IMPORTANCE_HIGH, title, text, key)
      .setStyle(Notification.BigTextStyle().bigText(text)).setAutoCancel(true).build()
    manager(context).notify(key, 1, notification)
  }

  /** Adds messages to the ones this chat still shows. */
  fun missed(context: Context, key: String, title: String, texts: List<String>) {
    val shown = manager(context).activeNotifications.firstOrNull { it.tag == key && it.id == 1 }?.notification?.extras?.getStringArrayList(MESSAGES).orEmpty()
    val messages = ArrayList((shown + texts).takeLast(10))
    val notification = builder(context, REPLIES, NotificationManager.IMPORTANCE_HIGH, title, messages.last(), key)
      .setStyle(Notification.BigTextStyle().bigText(messages.joinToString("\n\n"))).setNumber(messages.size)
      .addExtras(Bundle().apply { putStringArrayList(MESSAGES, messages) }).setAutoCancel(true).build()
    manager(context).notify(key, 1, notification)
  }

  fun clearReplies(context: Context) {
    val manager = manager(context)
    manager.activeNotifications.filter { it.tag != null && it.id == 1 }.forEach { manager.cancel(it.tag, it.id) }
  }
}
