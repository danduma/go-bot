package com.kami.notify

import android.app.ActivityManager
import android.content.Context
import android.util.Log
import androidx.work.Constraints
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.NetworkType
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.Worker
import androidx.work.WorkerParameters
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.TimeUnit

// Announces messages that Kami sent on its own while the app was closed.
// Android runs it about every 15 minutes, less often when the phone is idle.
class NoticeWorker(context: Context, parameters: WorkerParameters) : Worker(context, parameters) {
  override fun doWork(): Result {
    val saved = preferences(applicationContext)
    val server = saved.getString("server", null) ?: return Result.success()
    val token = saved.getString("token", null) ?: return Result.success()
    val seen = saved.getLong("seen", -1)
    return try {
      val connection = URL(server + "/v1/board/notices" + if (seen >= 0) "?after=$seen" else "").openConnection() as HttpURLConnection
      connection.connectTimeout = 10_000
      connection.readTimeout = 10_000
      connection.instanceFollowRedirects = false
      connection.setRequestProperty("Authorization", "Bearer $token")
      val body = try {
        if (connection.responseCode != 200) { Log.w(NAME, "The server answered " + connection.responseCode); return Result.success() }
        JSONObject(connection.inputStream.bufferedReader().use { it.readText() })
      } finally { connection.disconnect() }
      val process = ActivityManager.RunningAppProcessInfo().also { ActivityManager.getMyMemoryState(it) }
      val open = process.importance == ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND
      if (!open && saved.getLong("seen", -1) == seen) {
        val notices = body.getJSONArray("notices")
        // A chat has one notification, so it holds every message that was missed.
        (0 until notices.length()).map { notices.getJSONObject(it) }.groupBy { it.getString("sessionId") }
          .forEach { (session, rows) ->
            Notifications.missed(applicationContext, session, body.optString("name", "Kami"), rows.map { plain(it.getString("text")) }, rows.map { it.optString("messageId") }.filter { it.isNotEmpty() },
              rows.last().takeIf { it.optLong("messageSeq") > 0 }?.let { it.getString("messageId") + "#" + it.getLong("messageSeq") })
          }
      }
      remember(applicationContext, body.getLong("latest"))
      Result.success()
    } catch (error: Exception) { Log.w(NAME, "Could not check for messages", error); Result.success() } // The next run tries again from the same place.
  }

  companion object {
    private const val NAME = "kami-notices"
    internal fun preferences(context: Context) = context.getSharedPreferences(NAME, Context.MODE_PRIVATE)

    fun plain(text: String) = text.replace(Regex("!?\\[([^\\]]*)]\\([^)]*\\)"), "$1").replace(Regex("(\\*\\*|__|`)"), "")
      .replace(Regex("(?m)^\\s{0,3}(#{1,6}|>)\\s+"), "")
      .replace(Regex("(?m)^(\\s*)[-*]\\s+"), "$1• ").replace(Regex("\\n{2,}"), "\n").trim()

    fun remember(context: Context, seq: Long) { preferences(context).edit().putLong("seen", seq).apply() }

    fun watch(context: Context, server: String, account: String, token: String) {
      val saved = preferences(context)
      val edit = saved.edit()
      if (saved.getString("server", null) != server || saved.getString("account", null) != account) edit.remove("seen")
      edit.putString("server", server).putString("account", account).putString("token", token).apply()
      val work = PeriodicWorkRequestBuilder<NoticeWorker>(15, TimeUnit.MINUTES)
        .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build()).build()
      WorkManager.getInstance(context).enqueueUniquePeriodicWork(NAME, ExistingPeriodicWorkPolicy.KEEP, work)
    }

    fun stop(context: Context) {
      WorkManager.getInstance(context).cancelUniqueWork(NAME)
      preferences(context).edit().clear().apply()
    }
  }
}
