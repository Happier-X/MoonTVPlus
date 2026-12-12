package dev.mygo

import android.app.PictureInPictureParams
import android.content.pm.PackageManager
import android.util.Rational
import androidx.core.app.PictureInPictureModeChangedInfo
import androidx.core.util.Consumer
import android.content.pm.ActivityInfo
import android.content.Intent
import android.media.AudioManager
import kotlin.math.roundToInt
import androidx.lifecycle.Lifecycle
import android.provider.Settings
import android.net.Uri
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import java.util.UUID
import android.view.WindowInsets
import androidx.activity.ComponentActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import org.json.JSONObject
import java.util.Calendar

class MoonAndroidPlugin : MyGoPlugin {
    private val rooms = MoonRoomHost()
    private var previousOrientation: Int? = null

    // One visible official player owns the window override. Never write
    // Settings.System or keep a reference to a destroyed Activity.
    private var bufferKey = 0
    private var activeRender = java.lang.ref.WeakReference<MoonRender>(null)
    private var levelOwner = -1L
    private var levelDrag = -1L
    private var levelStart = 0f
    private var restoreLight: (() -> Unit)? = null

    private fun videoLevel(activity: ComponentActivity, args: JSONObject): Int {
        val owner = args.getLong("Owner")
        if (owner < levelOwner) return 0
        if (owner != levelOwner) {
            restoreLight?.invoke()
            levelOwner = owner
            levelDrag = -1
        }
        val kind = args.getString("Kind")
        if (kind.isEmpty()) {
            restoreLight?.invoke()
            levelDrag = -1
            return 0
        }
        check(activity.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED))
        val drag = args.getLong("Drag")
        val delta = args.getDouble("Delta").toFloat().coerceIn(-1f, 1f)
        if (kind == "音量") {
            val audio = activity.getSystemService(AudioManager::class.java)
            check(!audio.isVolumeFixed)
            val stream = AudioManager.STREAM_MUSIC
            val max = audio.getStreamMaxVolume(stream).coerceAtLeast(1)
            if (drag != levelDrag) levelStart = audio.getStreamVolume(stream).toFloat() / max
            levelDrag = drag
            val value = ((levelStart + delta).coerceIn(0f, 1f) * max).roundToInt()
            if (value != audio.getStreamVolume(stream)) audio.setStreamVolume(stream, value, 0)
            return audio.getStreamVolume(stream) * 100 / max
        }
        val window = activity.window
        val attrs = window.attributes
        if (restoreLight == null) {
            val original = attrs.screenBrightness
            val observer = object : DefaultLifecycleObserver {
                override fun onPause(owner: LifecycleOwner) { restoreLight?.invoke() }
            }
            restoreLight = {
                activity.lifecycle.removeObserver(observer)
                window.attributes = window.attributes.apply { screenBrightness = original }
                restoreLight = null
            }
            activity.lifecycle.addObserver(observer)
        }
        if (drag != levelDrag) {
            levelStart = attrs.screenBrightness.takeIf { it >= 0f }
                ?: (Settings.System.getInt(activity.contentResolver, Settings.System.SCREEN_BRIGHTNESS, 128) / 255f)
        }
        levelDrag = drag
        attrs.screenBrightness = (levelStart + delta).coerceIn(.02f, 1f)
        window.attributes = attrs
        return (attrs.screenBrightness * 100).roundToInt()
    }

    private fun navigateUp(reply: PluginReply) {
        val activity = PluginHost.activity as? ComponentActivity
            ?: return reply.failure(PluginFailure("NoActivity", "Android activity is unavailable"))
        val decor = activity.window.decorView
        val ime = WindowInsetsCompat.Type.ime()
        if (ViewCompat.getRootWindowInsets(decor)?.isVisible(ime) == true) {
            WindowInsetsControllerCompat(activity.window, decor).hide(ime)
        } else {
            // Share MyGoActivity's lifecycle-owned callback with the system back gesture/key.
            activity.onBackPressedDispatcher.onBackPressed()
        }
        reply.success(null)
    }

    @Suppress("DEPRECATION")
    private fun setFullscreen(enabled: Boolean) {
        val activity = PluginHost.activity as? ComponentActivity ?: return
        if (enabled) {
            if (previousOrientation == null) previousOrientation = activity.requestedOrientation
            activity.requestedOrientation = ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
        } else {
            val orientation = previousOrientation ?: return
            previousOrientation = null
            activity.requestedOrientation = orientation
        }
        if (android.os.Build.VERSION.SDK_INT >= 30) {
            activity.window.insetsController?.let {
                if (enabled) {
                    // Keep Android system gestures available while the bars are hidden.
                    it.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_DEFAULT
                    it.hide(WindowInsets.Type.systemBars())
                } else it.show(WindowInsets.Type.systemBars())
            }
        } else {
            activity.window.decorView.systemUiVisibility = if (enabled) 5894 else 0
        }
    }

    private fun pipAvailable(activity: ComponentActivity): Boolean {
        return activity.packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)
    }

    // Keep observing while Go replaces the decoder or advances an episode.
    private fun enterPip(key: Int): Boolean {
        val activity = PluginHost.activity as? ComponentActivity ?: return false
        if (!pipAvailable(activity) || activity.isInPictureInPictureMode ||
            !activity.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) return false
        val aspect = MoonMediaTracks.videoAspect(activity.window.decorView)
        val params = PictureInPictureParams.Builder().setAspectRatio(Rational(aspect, 1000)).build()
        val observer = object : DefaultLifecycleObserver, Consumer<PictureInPictureModeChangedInfo> {
            var ended = false
            fun finish(stopped: Boolean) {
                if (ended) return
                ended = true
                activity.removeOnPictureInPictureModeChangedListener(this)
                activity.lifecycle.removeObserver(this)
                PluginHost.emit("moonandroid", "pipExit", JSONObject().put("key", key).put("stopped", stopped))
            }
            override fun accept(info: PictureInPictureModeChangedInfo) {
                if (!info.isInPictureInPictureMode) finish(false)
            }
            override fun onStop(owner: LifecycleOwner) = finish(true)
            override fun onDestroy(owner: LifecycleOwner) = finish(true)
        }
        activity.addOnPictureInPictureModeChangedListener(observer)
        activity.lifecycle.addObserver(observer)
        if (runCatching { activity.enterPictureInPictureMode(params) }.getOrDefault(false)) return true
        observer.finish(false)
        return false
    }

    private fun saveVideoFrame(reply: PluginReply) {
        val activity = PluginHost.activity as? ComponentActivity
            ?: return reply.failure(PluginFailure("NoActivity", "No activity"))
        val frame = runCatching { MoonMediaTracks.captureFrame(activity.window.decorView) }
            .getOrNull() ?: return reply.failure(PluginFailure("NoFrame", "No active frame"))
        val key = "moon-frame-" + UUID.randomUUID()
        lateinit var launcher: androidx.activity.result.ActivityResultLauncher<String>
        val observer = object : DefaultLifecycleObserver {
            override fun onDestroy(owner: LifecycleOwner) {
                launcher.unregister()
                frame.recycle()
                reply.failure(PluginFailure("Cancelled", "Activity destroyed"))
            }
        }
        fun detach() {
            activity.lifecycle.removeObserver(observer)
            launcher.unregister()
        }
        launcher = activity.activityResultRegistry.register(key, ActivityResultContracts.CreateDocument("image/png")) { uri ->
            detach()
            if (uri == null || uri.scheme != "content") {
                frame.recycle()
                reply.success(false)
                return@register
            }
            Thread {
                val saved = runCatching {
                    requireNotNull(activity.contentResolver.openOutputStream(uri, "w")).use {
                        check(frame.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it))
                    }
                }
                frame.recycle()
                activity.runOnUiThread {
                    saved.fold({ reply.success(true) }, { reply.failure(PluginFailure("Write", "Cannot save frame")) })
                }
            }.start()
        }
        activity.lifecycle.addObserver(observer)
        runCatching { launcher.launch("MoonTVPlus-" + System.currentTimeMillis() + ".png") }.onFailure {
            detach()
            frame.recycle()
            reply.failure(PluginFailure("Unavailable", "No document picker"))
        }
    }

    private fun pickSubtitle(reply: PluginReply) {
        val activity = PluginHost.activity as? ComponentActivity
            ?: return reply.failure(PluginFailure("NoActivity", "No activity"))
        val key = "moon-subtitle-" + UUID.randomUUID().toString()
        lateinit var launcher: androidx.activity.result.ActivityResultLauncher<Array<String>>
        val observer = object : DefaultLifecycleObserver {
            override fun onDestroy(owner: LifecycleOwner) {
                launcher.unregister()
                reply.failure(PluginFailure("Cancelled", "Activity destroyed"))
            }
        }
        fun cleanup() {
            activity.lifecycle.removeObserver(observer)
            launcher.unregister()
        }
        launcher = activity.activityResultRegistry.register(key, ActivityResultContracts.OpenDocument()) { uri ->
            cleanup()
            if (uri == null || uri.scheme != "content") {
                reply.success("")
                return@register
            }
            Thread {
                val result = runCatching {
                    val limit = 2 * 1024 * 1024
                    requireNotNull(activity.contentResolver.openInputStream(uri)).use { input ->
                        val data = ByteArray(limit + 1)
                        var size = 0
                        while (size <= limit) {
                            val n = input.read(data, size, data.size - size)
                            if (n <= 0) break
                            size += n
                        }
                        require(size <= limit)
                        String(data, 0, size, Charsets.UTF_8)
                    }
                }
                activity.runOnUiThread {
                    result.fold({ reply.success(it) }, { reply.failure(PluginFailure("Read", "Unreadable subtitle")) })
                }
            }.start()
        }
        activity.lifecycle.addObserver(observer)
        runCatching { launcher.launch(arrayOf("*/*")) }.onFailure {
            cleanup()
            reply.failure(PluginFailure("Unavailable", "No document picker"))
        }
    }

    private fun launchAction(method: String, args: JSONObject, reply: PluginReply) {
        val activity = PluginHost.activity as? ComponentActivity
            ?: return reply.failure(PluginFailure("NoActivity", "No activity"))
        val intent = when (method) {
            "siteLogin" -> {
                val base = Uri.parse(args.optString("base"))
                if (base.scheme != "https" || base.host.isNullOrEmpty() || base.userInfo != null ||
                    !base.path.isNullOrEmpty() || base.query != null || base.fragment != null) {
                    return reply.failure(PluginFailure("Invalid", "Invalid login origin"))
                }
                val path = args.optString("path")
                if (path !in setOf("register", "login", "qr-login")) {
                    return reply.failure(PluginFailure("Invalid", "Invalid login path"))
                }
                val target = base.buildUpon().appendPath(path)
                if (path == "qr-login") {
                    val token = args.optString("token")
                    if (token.isBlank()) return reply.failure(PluginFailure("Invalid", "Missing session"))
                    target.appendQueryParameter("token", token)
                }
                Intent(Intent.ACTION_VIEW, target.build()).addCategory(Intent.CATEGORY_BROWSABLE)
            }
            "openLive" -> {
                val url = Uri.parse(args.optString("url"))
                if (url.scheme != "https" || url.host.isNullOrEmpty() || url.userInfo != null) {
                    return reply.failure(PluginFailure("Invalid", "Invalid media URL"))
                }
                val mime = if (args.optBoolean("flv")) "video/x-flv" else "application/x-mpegURL"
                val target = Intent(Intent.ACTION_VIEW).setDataAndType(url, mime)
                Intent.createChooser(target, "选择直播播放器")
            }
            "castSettings" -> Intent(Settings.ACTION_CAST_SETTINGS)
            "telegram", "telegramBind" -> {
                val bot = args.optString("bot")
                val token = args.optString("token")
                if (!bot.matches(Regex("[A-Za-z0-9_]{1,64}")) || token.isBlank()) {
                    return reply.failure(PluginFailure("Invalid", "Invalid Telegram link"))
                }
                val link = Uri.Builder().scheme("https").authority("t.me").appendPath(bot)
                    .appendQueryParameter("start", (if (method == "telegramBind") "bind_" else "login_") + token).build()
                Intent(Intent.ACTION_VIEW, link)
            }
            else -> return reply.failure(PluginFailure("Unknown", "Unknown action"))
        }
        runCatching { activity.startActivity(intent) }
            .onSuccess { reply.success(null) }
            .onFailure { reply.failure(PluginFailure("Unavailable", "No handler")) }
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "releaseUpdateDevice", "releaseUpdateValidate", "releaseUpdateInstall" -> {
                callMoonUpdate(method, args, reply)
                return
            }
            "roomMedia" -> {
                rooms.call(args)
                reply.success(null)
                return
            }
            "audioTracks" -> {
                val activity = PluginHost.activity as? ComponentActivity
                    ?: return reply.failure(PluginFailure("NoActivity", "No activity"))
                runCatching { MoonMediaTracks.audioTracks(activity.window.decorView, args) }
                    .onSuccess { reply.success(it) }
                    .onFailure { reply.failure(PluginFailure("NoTracks", "No active audio tracks")) }
                return
            }
            "videoWifi" -> {
                reply.success(runCatching {
                    val cm = (PluginHost.activity as ComponentActivity).getSystemService(ConnectivityManager::class.java)
                    val caps = cm.getNetworkCapabilities(cm.activeNetwork)
                    caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) &&
                        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) &&
                        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)
                }.getOrDefault(false))
                return
            }
            "renderVideo" -> {
                reply.success(runCatching {
                    val session = activeRender.get()
                    if (session == null || session.key != args.optInt("key")) false
                    else if (args.optString("kind") == "close") {
                        session.close()
                        true
                    } else session.apply(args)
                }.getOrDefault(false))
                return
            }
            "videoBuffer" -> {
                val key = args.optInt("key")
                if (key > bufferKey) runCatching {
                    val activity = PluginHost.activity as ComponentActivity
                    if (!args.optBoolean("live")) MoonMediaTracks.watchBuffer(activity.window.decorView) { _, percent ->
                        PluginHost.emit("moonandroid", "videoBuffer", JSONObject().put("key", key).put("percent", percent))
                    }
                    activeRender.get()?.close()
                    activeRender = java.lang.ref.WeakReference(MoonMediaTracks.bindRenderer(activity.window.decorView, key))
                    bufferKey = key
                }
                reply.success(bufferKey == key)
                return
            }
            "videoLevel" -> {
                runCatching { videoLevel(PluginHost.activity as ComponentActivity, args) }
                    .onSuccess { reply.success(it) }
                    .onFailure { reply.failure(PluginFailure("Unavailable", "Level unavailable")) }
                return
            }
            "calendarWeekday" -> {
                reply.success(Calendar.getInstance().get(Calendar.DAY_OF_WEEK) - Calendar.SUNDAY)
                return
            }
            "backgroundInbox" -> return MoonInboxJob.call(args, reply)
            "enhanceVideo" -> {
                val strength = args.optInt("strength", 0)
                val activity = PluginHost.activity as? ComponentActivity
                val level = if (activity == null || android.os.Build.VERSION.SDK_INT < 33) -1
                    else runCatching {
                        MoonVideoEffect.apply(MoonMediaTracks.activeVideo(activity.window.decorView), strength)
                    }.getOrDefault(-1)
                reply.success(level)
                return
            }
            "pipAvailable" -> {
                reply.success(runCatching { pipAvailable(PluginHost.activity as ComponentActivity) }.getOrDefault(false))
                return
            }
            "enterPip" -> {
                reply.success(runCatching { enterPip(args.getInt("key")) }.getOrDefault(false))
                return
            }
            "saveVideoFrame" -> return saveVideoFrame(reply)
            "pickSubtitle" -> return pickSubtitle(reply)
            "castSettings", "telegram", "telegramBind", "openLive", "siteLogin" -> return launchAction(method, args, reply)
            "navigateUp" -> return navigateUp(reply)
            "fullscreen" -> setFullscreen(args.optBoolean("enabled"))
            else -> return reply.failure(PluginFailure("NoMethod", method))
        }
        reply.success(null)
    }
}
