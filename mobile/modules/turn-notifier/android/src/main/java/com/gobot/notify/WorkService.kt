package com.gobot.notify

import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import com.facebook.react.HeadlessJsTaskService
import com.facebook.react.bridge.Arguments
import com.facebook.react.jstasks.HeadlessJsTaskConfig

// Keeps the live connection and JavaScript timers running while a reply that
// was started in the app finishes in the background. The JavaScript task ends
// the service, so it never needs to be stopped from outside.
class WorkService : HeadlessJsTaskService() {
  override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
    val notification = Notifications.working(this, intent?.getStringExtra("title") ?: "Go Bot", intent?.getStringExtra("text") ?: "")
    if (Build.VERSION.SDK_INT >= 29) startForeground(Notifications.WORK_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
    else startForeground(Notifications.WORK_ID, notification)
    super.onStartCommand(intent, flags, startId)
    return START_NOT_STICKY
  }
  override fun getTaskConfig(intent: Intent?) = HeadlessJsTaskConfig("GoBotBackgroundWork", Arguments.createMap(), 0, true)
  // Android 15 limits how long a data sync service may run.
  override fun onTimeout(startId: Int, fgsType: Int) { stopSelf() }
  override fun onTaskRemoved(rootIntent: Intent?) { stopSelf() }
}
