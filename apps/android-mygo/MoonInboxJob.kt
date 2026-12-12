package dev.mygo

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PersistableBundle
import androidx.activity.ComponentActivity
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import org.json.JSONObject
import java.net.URI
import java.security.MessageDigest
import java.util.UUID
import javax.net.ssl.HttpsURLConnection

// Opt-in polling for the current login only. Job extras contain no bearer
// token. The existing MyGo Keystore record must match before each request.
class MoonInboxJob : JobService() {
    companion object {
        private const val JOB = 0x4d5449
        private const val CHANNEL = "moon-inbox"
        private const val INTERVAL = 30L * 60 * 1000

        private fun jobs(c: Context) = c.getSystemService(JobScheduler::class.java)!!
        private fun notices(c: Context) = c.getSystemService(NotificationManager::class.java)!!
        private fun state(c: Context) = c.getSharedPreferences(CHANNEL, Context.MODE_PRIVATE)
        private fun clear(c: Context) {
            state(c).edit().clear().apply()
            jobs(c).cancel(JOB)
            notices(c).cancel(JOB)
        }

        private fun endpoint(target: String): URI {
            val uri = URI(target)
            require(uri.scheme == "https" && !uri.host.isNullOrBlank() && uri.userInfo == null &&
                uri.query == null && uri.fragment == null && uri.rawPath.endsWith("/api/notifications"))
            return uri
        }

        private fun token(c: Context, target: String, signature: String): String? {
            val secret = Secrets.get(c, SecretGetCall(c.packageName, "moontv-session-token"))
            if (!secret.found || secret.error.isNotEmpty()) return null
            val value = secret.value.toString(Charsets.UTF_8).trim()
            if (value.isEmpty() || value.any { it == '\r' || it == '\n' }) return null
            val hash = MessageDigest.getInstance("SHA-256").digest((target + "\n" + value).toByteArray())
            return value.takeIf { hash.joinToString("") { "%02x".format(it) } == signature }
        }

        private fun configure(c: Context, args: JSONObject): String {
            val action = args.getString("action")
            val sig = args.optString("signature")
            val prefs = state(c)
            val binding = prefs.getString("binding", null)
            if (action == "disable") {
                clear(c)
                return "off"
            }
            if (action == "count") {
                if (binding == sig) {
                    prefs.edit().putInt("count", args.getInt("count")).apply()
                    notices(c).cancel(JOB)
                }
                return "ok"
            }
            if (action == "status") {
                return if (binding == sig && jobs(c).getPendingJob(JOB) != null) "on" else "off"
            }
            require(action == "enable")
            val target = args.getString("target")
            endpoint(target)
            val nm = notices(c)
            nm.createNotificationChannel(NotificationChannel(CHANNEL, "站点未读提醒", NotificationManager.IMPORTANCE_LOW))
            if (!nm.areNotificationsEnabled() || nm.getNotificationChannel(CHANNEL)?.importance == 0) return "permission"
            if (token(c, target, sig) == null) return "session"
            val extras = PersistableBundle().apply {
                putString("target", target)
                putString("signature", sig)
            }
            val job = JobInfo.Builder(JOB, ComponentName(c, MoonInboxJob::class.java))
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setPeriodic(INTERVAL)
                .setExtras(extras)
                .build()
            if (jobs(c).schedule(job) != JobScheduler.RESULT_SUCCESS) return "failed"
            prefs.edit().putString("binding", sig).putInt("count", args.optInt("count")).apply()
            return "on"
        }

        fun call(args: JSONObject, reply: PluginReply) {
            val a = PluginHost.activity as? ComponentActivity ?: return reply.success("failed")
            fun applyChoice() {
                reply.success(runCatching { configure(a, args) }.getOrDefault("failed"))
            }
            if (args.optString("action") != "enable" || Build.VERSION.SDK_INT < 33 ||
                a.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) {
                return applyChoice()
            }
            lateinit var launcher: ActivityResultLauncher<String>
            val observer = object : DefaultLifecycleObserver {
                override fun onDestroy(owner: LifecycleOwner) {
                    launcher.unregister()
                    reply.success("failed")
                }
            }
            fun release() {
                a.lifecycle.removeObserver(observer)
                launcher.unregister()
            }
            launcher = a.activityResultRegistry.register("inbox-" + UUID.randomUUID(), ActivityResultContracts.RequestPermission()) {
                release()
                if (it) applyChoice() else reply.success("permission")
            }
            a.lifecycle.addObserver(observer)
            runCatching { launcher.launch(Manifest.permission.POST_NOTIFICATIONS) }.onFailure {
                release()
                reply.success("permission")
            }
        }
    }

    private var current: JobParameters? = null
    @Volatile private var connection: HttpsURLConnection? = null

    private fun visible(): Boolean {
        val a = PluginHost.activity as? ComponentActivity ?: return false
        return a.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
    }

    private fun unread(target: String, sig: String): Int? {
        val url = endpoint(target).toURL()
        val value = token(this, target, sig) ?: return -1
        val conn = url.openConnection() as HttpsURLConnection
        connection = conn
        try {
            conn.instanceFollowRedirects = false
            conn.connectTimeout = 8000
            conn.readTimeout = 10000
            conn.useCaches = false
            conn.setRequestProperty("Authorization", "Bearer $value")
            conn.setRequestProperty("Accept", "application/json")
            if (state(this).getString("binding", null) != sig) return null
            when (conn.responseCode) {
                401, 403 -> return -1
                200 -> Unit
                else -> return null
            }
            // Decode just the count, never keep the notification bodies.
            val stream = object : java.io.FilterInputStream(conn.inputStream) {
                var left = 2 * 1024 * 1024
                override fun read(): Int {
                    if (left-- <= 0) return -1
                    return super.read()
                }
                override fun read(buffer: ByteArray, offset: Int, length: Int): Int {
                    if (left <= 0) return -1
                    val n = super.read(buffer, offset, minOf(left, length))
                    if (n > 0) left -= n
                    return n
                }
            }
            return android.util.JsonReader(stream.reader(Charsets.UTF_8)).use { reader ->
                var count: Int? = null
                reader.beginObject()
                while (reader.hasNext()) {
                    if (reader.nextName() == "unreadCount") {
                        count = reader.nextInt().takeIf { it >= 0 }
                        break
                    }
                    reader.skipValue()
                }
                count
            }
        } finally {
            conn.disconnect()
            connection = null
        }
    }

    private fun display(count: Int) {
        val prefs = state(this)
        val previous = prefs.getInt("count", 0)
        prefs.edit().putInt("count", count).apply()
        val nm = notices(this)
        if (count == 0) nm.cancel(JOB)
        if (count <= previous) return
        val intent = packageManager.getLaunchIntentForPackage(packageName) ?: return
        val tap = PendingIntent.getActivity(this, JOB, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val n = Notification.Builder(this, CHANNEL)
            .setSmallIcon(applicationInfo.icon)
            .setContentTitle("MoonTVPlus")
            .setContentText("有 $count 条未读通知")
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setContentIntent(tap).setAutoCancel(true).build()
        nm.notify(JOB, n)
    }

    override fun onStartJob(p: JobParameters): Boolean {
        val target = p.extras.getString("target") ?: return false
        val sig = p.extras.getString("signature") ?: return false
        if (visible() || !notices(this).areNotificationsEnabled()) return false
        current = p
        Thread({
            val count = runCatching { unread(target, sig) }.getOrNull()
            Handler(Looper.getMainLooper()).post {
                if (current !== p) return@post
                current = null
                val valid = state(this).getString("binding", null) == sig
                if (valid && count != null && count >= 0 && !visible()) runCatching { display(count) }
                jobFinished(p, false)
                if (valid && count == -1) clear(this)
            }
        }, "moon-inbox").start()
        return true
    }

    override fun onStopJob(p: JobParameters): Boolean {
        if (current === p) {
            current = null
            connection?.disconnect()
        }
        return false
    }
}
