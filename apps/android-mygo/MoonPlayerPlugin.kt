package dev.mygo

import android.app.Activity
import android.content.Context
import android.content.pm.ActivityInfo
import android.os.Handler
import android.os.Looper
import android.view.TextureView
import android.view.Gravity
import android.view.View
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.Lifecycle
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.widget.FrameLayout
import android.widget.PopupMenu
import android.widget.TextView
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.Player
import androidx.media3.common.VideoSize
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.ui.SubtitleView
import androidx.media3.common.text.CueGroup
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.AspectRatioFrameLayout
import okhttp3.OkHttpClient
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import org.json.JSONObject
import java.io.IOException
import java.util.Calendar

private val mediaHTTP = OkHttpClient.Builder().followSslRedirects(false).build()
private class MediaSessionExpired : IOException()

@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
private class MoonPlayerView(context: Context, private val id: Long, args: JSONObject) : FrameLayout(context) {
    private val site = args.optString("site").toHttpUrlOrNull()
    @Volatile private var token = args.optString("token")
    private val plainHost = args.optString("plainHost")
    private val introMs = args.optLong("introMs").coerceIn(0L, 600_000L)
    private val outroMs = args.optLong("outroMs").coerceIn(0L, 600_000L)
    private var introHandled = false
    private var outroHandled = false
    private val client = mediaHTTP.newBuilder().addNetworkInterceptor { chain ->
        val request = chain.request()
        val url = request.url
        if (url.scheme != "https" && url.host != plainHost) throw IOException("Unsupported media transport")
        val builder = request.newBuilder().removeHeader("Authorization").removeHeader("Cookie")
        val session = token
        val authenticated = site != null && url.host == site.host && url.port == site.port &&
            url.scheme == site.scheme && session.isNotEmpty()
        if (authenticated) {
            builder.header("Authorization", "Bearer $session").header("Cookie", "auth=$session")
        }
        val response = chain.proceed(builder.build())
        if (authenticated && response.code == 401) {
            response.close()
            throw MediaSessionExpired()
        }
        response
    }.build()
    private val dataSource = OkHttpDataSource.Factory(client).setUserAgent("MoonTVPlus-MyGo/0.3 (Android)")
    val player = ExoPlayer.Builder(context)
        .setMediaSourceFactory(DefaultMediaSourceFactory(dataSource)).build()
    private val activity = PluginHost.activity ?: context as? Activity
    private val previousOrientation = activity?.requestedOrientation
    private var fullscreen = false
    private val declaredLive = args.optBoolean("live")
    private var resolvedLive = false
    private val live get() = declaredLive || resolvedLive || player.isCurrentMediaItemLive
    private var resumePosition = args.optLong("positionMS").coerceAtLeast(0)
    private val rates = args.getJSONArray("rates")
    private val hasEpisodes = args.optBoolean("hasEpisodes")
    private var resumeOnForeground = true
    private var prepared = false
    private val frame = AspectRatioFrameLayout(context)
    private val status = TextView(context)
    private val controls = MoonPlaybackControls(context, player, args.optLong("jumpSeconds", 10L),
        { live }, { action("fullscreen") }, ::populateOptions)
    private val handler = Handler(Looper.getMainLooper())
    private val ticker = object : Runnable {
        override fun run() {
            if (player.isPlaying) {
                skipOpeningAndEnding()
                controls.refresh()
                send()
            }
            handler.postDelayed(this, 500)
        }
    }

    private val lifecycle = (activity as? ComponentActivity)?.lifecycle
    private val lifecycleObserver = object : DefaultLifecycleObserver {
        override fun onPause(owner: LifecycleOwner) {
            resumeOnForeground = player.playWhenReady && player.playerError == null &&
                player.playbackState != Player.STATE_ENDED
            player.pause()
            send(checkpoint = true)
        }

        override fun onResume(owner: LifecycleOwner) {
            if (resumeOnForeground && player.playerError == null) player.play()
            resumeOnForeground = false
            if (fullscreen) applySystemBars()
        }
    }

    init {
        setBackgroundColor(android.graphics.Color.BLACK)
        val texture = TextureView(context)
        val subtitles = SubtitleView(context)
        subtitles.setUserDefaultStyle()
        subtitles.setUserDefaultTextSize()
        addView(frame, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT, Gravity.TOP))
        frame.addView(texture, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        frame.addView(subtitles, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        addView(controls, LayoutParams(-1, -2, Gravity.BOTTOM))
        status.setTextColor(android.graphics.Color.WHITE)
        status.setBackgroundColor(0xe6191919.toInt())
        val padding = (8 * resources.displayMetrics.density).toInt()
        status.setPadding(padding, padding, padding, padding)
        status.accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        status.visibility = View.GONE
        addView(status, LayoutParams(-2, -2, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        player.setVideoTextureView(texture)
        player.setAudioAttributes(androidx.media3.common.AudioAttributes.DEFAULT, true)
        player.setHandleAudioBecomingNoisy(true)
        player.trackSelectionParameters = player.trackSelectionParameters.buildUpon()
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true).build()
        player.addListener(object : Player.Listener {
            override fun onCues(cueGroup: CueGroup) { subtitles.setCues(cueGroup.cues) }
            override fun onVideoSizeChanged(size: VideoSize) {
                if (size.height > 0) frame.setAspectRatio(size.width * size.pixelWidthHeightRatio / size.height)
            }
            override fun onEvents(player: Player, events: Player.Events) {
                if (!resolvedLive && player.isCurrentMediaItemLive) {
                    resolvedLive = true
                    player.setPlaybackSpeed(1f)
                    if (resumePosition > 0) player.seekToDefaultPosition()
                    resumePosition = 0
                }
                if (player.duration > 0 && resumePosition > 0) {
                    // Episode cuts can have different lengths on another source.
                    if (resumePosition >= player.duration) player.seekToDefaultPosition()
                    resumePosition = 0
                }
                if (player.playbackState == Player.STATE_READY) prepared = true
                controls.refresh()
                val message = when {
                    player.playbackState != Player.STATE_BUFFERING -> ""
                    !prepared -> "正在加载…"
                    player.playWhenReady -> "正在缓冲…"
                    else -> ""
                }
                if (status.text != message) status.text = message
                status.visibility = if (message.isEmpty()) View.GONE else View.VISIBLE
                keepScreenOn = player.playWhenReady && player.playerError == null && player.playbackState != Player.STATE_ENDED
                send()
            }
        })
        val item = MediaItem.Builder().setUri(args.getString("source"))
        if (args.optBoolean("hls")) item.setMimeType(MimeTypes.APPLICATION_M3U8)
        player.setMediaItem(item.build(), if (declaredLive || resumePosition == 0L) C.TIME_UNSET else resumePosition)
        if (!declaredLive) player.setPlaybackSpeed(args.optDouble("rate", 1.0).toFloat())
        if (lifecycle == null) player.play()
        player.prepare()
        lifecycle?.addObserver(lifecycleObserver)
        handler.post(ticker)
    }

    private fun skipOpeningAndEnding() {
        val duration = player.duration
        if (live || !player.isCurrentMediaItemSeekable || duration <= 0) return
        val position = player.currentPosition
        if (!introHandled) {
            introHandled = true
            if (introMs in 1L until duration && position < introMs) {
                player.seekTo(introMs)
                return
            }
        }
        if (!outroHandled && outroMs in 1L until duration && position >= duration - outroMs) {
            outroHandled = true
            player.seekTo(duration)
        }
    }

    fun retry(args: JSONObject) {
        if (args.has("token")) token = args.getString("token")
        if (live) player.seekToDefaultPosition()
        player.prepare()
        if (lifecycle == null || lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) player.play()
        else resumeOnForeground = true
    }

    private fun action(name: String) {
        PluginHost.emit("moonplayer", "action", JSONObject().put("id", id).put("name", name))
    }

    private fun populateOptions(menu: PopupMenu) {
        val actions = mutableMapOf<Int, () -> Unit>()
        fun add(label: String, click: () -> Unit) {
            val key = actions.size + 1
            menu.menu.add(0, key, key, label)
            actions[key] = click
        }
        if (hasEpisodes && fullscreen) add("选集 / 换源") { action("episodes") }
        if (!live) {
            val speeds = menu.menu.addSubMenu("倍速")
            for (i in 0 until rates.length()) {
                val speed = rates.getDouble(i).toFloat()
                val key = 100 + i
                speeds.add(1, key, i, "${rates.getString(i).removeSuffix(".0")}×")
                    .setCheckable(true).isChecked = player.playbackParameters.speed == speed
                actions[key] = { player.setPlaybackSpeed(speed) }
            }
        }
        if (trackOptions(C.TRACK_TYPE_VIDEO).size > 1) {
            add("切换画质 · ${trackLabel(C.TRACK_TYPE_VIDEO, videoOption).ifEmpty { "自动" }}") {
                switchTrack(C.TRACK_TYPE_VIDEO)
            }
        }
        if (trackOptions(C.TRACK_TYPE_AUDIO).size > 1) {
            add("切换音轨 · ${trackLabel(C.TRACK_TYPE_AUDIO, audioOption).ifEmpty { "自动" }}") {
                switchTrack(C.TRACK_TYPE_AUDIO)
            }
        }
        if (trackOptions(C.TRACK_TYPE_TEXT).isNotEmpty()) {
            add("切换字幕 · ${trackLabel(C.TRACK_TYPE_TEXT, subtitleOption).ifEmpty { "关" }}") {
                switchTrack(C.TRACK_TYPE_TEXT)
            }
        }
        if (actions.isEmpty()) menu.menu.add("暂无可用设置").isEnabled = false
        menu.setOnMenuItemClickListener { item ->
            actions[item.itemId]?.invoke()
            true
        }
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        // Keep the controls out of the picture and subtitle area in both orientations.
        controls.measure(widthMeasureSpec, View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED))
        (frame.layoutParams as LayoutParams).bottomMargin = controls.measuredHeight
        super.onMeasure(widthMeasureSpec, heightMeasureSpec)
    }

    private fun trackOptions(type: Int) = player.currentTracks.groups
        .filter { it.type == type }
        .flatMap { group -> (0 until group.length).filter { group.isTrackSupported(it) }.map { group to it } }

    private fun trackLabel(type: Int, option: Int): String {
        val (group, index) = trackOptions(type).getOrNull(option) ?: return ""
        val format = group.getTrackFormat(index)
        if (type == C.TRACK_TYPE_VIDEO && format.height > 0) return "${format.height}p"
        return format.label ?: format.language ?: "${option + 1}"
    }

    private var audioOption = -1
    private var subtitleOption = -1
    private var videoOption = -1

    fun switchTrack(type: Int) {
        val options = trackOptions(type)
        if (options.isEmpty()) return
        val current = when (type) {
            C.TRACK_TYPE_AUDIO -> audioOption
            C.TRACK_TYPE_TEXT -> subtitleOption
            else -> videoOption
        }
        val next = if (current + 1 >= options.size) -1 else current + 1
        val builder = player.trackSelectionParameters.buildUpon().clearOverridesOfType(type)
        builder.setTrackTypeDisabled(type, type == C.TRACK_TYPE_TEXT && next < 0)
        options.getOrNull(next)?.let { (group, index) ->
            builder.addOverride(TrackSelectionOverride(group.mediaTrackGroup, index))
        }
        player.trackSelectionParameters = builder.build()
        when (type) {
            C.TRACK_TYPE_AUDIO -> audioOption = next
            C.TRACK_TYPE_TEXT -> subtitleOption = next
            else -> videoOption = next
        }
        send()
    }

    fun send(checkpoint: Boolean = false) {
        val duration = player.duration.takeIf { it > 0 } ?: 0
        val unauthorized = generateSequence<Throwable>(player.playerError) { it.cause }
            .any { it is MediaSessionExpired }
        PluginHost.emit("moonplayer", "state", JSONObject().put("id", id)
            .put("checkpoint", checkpoint)
            .put("ready", prepared)
            .put("live", live)
            .put("ended", player.playbackState == Player.STATE_ENDED)
            .put("positionMS", player.currentPosition).put("durationMS", duration)
            .put("unauthorized", unauthorized)
            .put("error", if (unauthorized) "播放会话已失效" else player.playerError?.errorCodeName ?: ""))
    }

    fun fullScreen(enabled: Boolean) {
        val activity = activity ?: return
        if (fullscreen == enabled) return
        fullscreen = enabled
        controls.fullscreenChanged(enabled)
        requestLayout()
        activity.requestedOrientation = if (enabled) ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
            else previousOrientation ?: ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
        applySystemBars()
    }

    @Suppress("DEPRECATION")
    private fun applySystemBars() {
        val activity = activity ?: return
        val enabled = fullscreen
        if (android.os.Build.VERSION.SDK_INT >= 30) {
            activity.window.insetsController?.let {
                if (enabled) {
                    it.systemBarsBehavior = WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
                    it.hide(WindowInsets.Type.systemBars())
                } else it.show(WindowInsets.Type.systemBars())
            }
        } else {
            activity.window.decorView.systemUiVisibility = if (enabled) 5894 else 0
        }
    }

    fun dispose() {
        controls.closeMenu()
        lifecycle?.removeObserver(lifecycleObserver)
        fullScreen(false)
        handler.removeCallbacks(ticker)
        player.release()
        keepScreenOn = false
    }
}

class MoonPlayerPlugin : MyGoPlugin {
    private val views = mutableMapOf<Long, MoonPlayerView>()
    private var navigationActivity: ComponentActivity? = null
    private var navigationCallback: OnBackPressedCallback? = null

    private fun attachNavigation() {
        val activity = PluginHost.activity as? ComponentActivity ?: return
        if (activity === navigationActivity) return
        navigationCallback?.remove()
        val callback = object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                PluginHost.emit("moonplayer", "back", null)
            }
        }
        activity.onBackPressedDispatcher.addCallback(activity, callback)
        activity.lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onDestroy(owner: LifecycleOwner) {
                if (navigationActivity === activity) {
                    navigationActivity = null
                    navigationCallback = null
                }
            }
        })
        navigationActivity = activity
        navigationCallback = callback
    }

    init {
        PluginHost.registerView("moonplayer") { context, id, args ->
            MoonPlayerView(context, id, args).also { views[id] = it }
        }
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "releaseUpdateDevice", "releaseUpdateValidate", "releaseUpdateInstall" -> {
                callMoonUpdate(method, args, reply)
                return
            }
            "calendarWeekday" -> {
                reply.success(Calendar.getInstance().get(Calendar.DAY_OF_WEEK) - Calendar.SUNDAY)
                return
            }
            "attachNavigation" -> {
                attachNavigation()
                reply.success(null)
                return
            }
            "background" -> {
                PluginHost.activity?.moveTaskToBack(true)
                reply.success(null)
                return
            }
        }
        val id = args.optLong("id")
        val view = views[id] ?: return reply.failure(PluginFailure("NoView"))
        when (method) {
            "fullscreen" -> view.fullScreen(args.optBoolean("enabled"))
            "retry" -> view.retry(args)
            "dispose" -> views.remove(id)?.dispose()
            else -> return reply.failure(PluginFailure("NoMethod", method))
        }
        reply.success(null)
    }
}
