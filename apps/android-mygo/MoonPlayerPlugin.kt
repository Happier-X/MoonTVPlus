package dev.mygo

import android.app.Activity
import android.content.Context
import android.content.pm.ActivityInfo
import android.os.Handler
import android.os.Looper
import android.view.TextureView
import android.view.Gravity
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import android.view.ViewGroup
import android.view.WindowInsets
import android.view.WindowInsetsController
import android.view.WindowManager
import android.widget.FrameLayout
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
    private val handler = Handler(Looper.getMainLooper())
    private val ticker = object : Runnable {
        override fun run() {
            if (player.isPlaying) {
                skipOpeningAndEnding()
                send()
            }
            handler.postDelayed(this, 500)
        }
    }

    private val lifecycle = (activity as? ComponentActivity)?.lifecycle
    private val lifecycleObserver = object : DefaultLifecycleObserver {
        override fun onPause(owner: LifecycleOwner) {
            if (player.playWhenReady) {
                player.pause()
                send(checkpoint = true)
            }
        }
    }

    init {
        setBackgroundColor(android.graphics.Color.BLACK)
        val frame = AspectRatioFrameLayout(context)
        val texture = TextureView(context)
        val subtitles = SubtitleView(context)
        subtitles.setUserDefaultStyle()
        subtitles.setUserDefaultTextSize()
        addView(frame, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT, Gravity.CENTER))
        frame.addView(texture, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        frame.addView(subtitles, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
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
                if (player.playWhenReady && player.playerError == null && player.playbackState != Player.STATE_ENDED) activity?.window?.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                else activity?.window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
                send()
            }
        })
        val item = MediaItem.Builder().setUri(args.getString("source"))
        if (args.optBoolean("hls")) item.setMimeType(MimeTypes.APPLICATION_M3U8)
        player.setMediaItem(item.build(), args.optLong("positionMS").coerceAtLeast(0))
        player.setPlaybackSpeed(args.optDouble("rate", 1.0).toFloat())
        player.playWhenReady = true
        player.prepare()
        lifecycle?.addObserver(lifecycleObserver)
        handler.post(ticker)
    }

    private fun skipOpeningAndEnding() {
        val duration = player.duration
        if (player.isCurrentMediaItemLive || !player.isCurrentMediaItemSeekable || duration <= 0) return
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
        player.prepare()
        player.play()
    }

    private fun trackOptions(type: Int) = player.currentTracks.groups
        .filter { it.type == type }
        .flatMap { group -> (0 until group.length).filter { group.isTrackSupported(it) }.map { group to it } }

    private fun trackLabel(type: Int, option: Int): String {
        val (group, index) = trackOptions(type).getOrNull(option) ?: return ""
        val format = group.getTrackFormat(index)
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
        val duration = player.duration.let { if (it == C.TIME_UNSET) 0 else it }
        val unauthorized = generateSequence<Throwable>(player.playerError) { it.cause }
            .any { it is MediaSessionExpired }
        PluginHost.emit("moonplayer", "state", JSONObject().put("id", id)
            .put("checkpoint", checkpoint)
            .put("ready", player.playbackState == Player.STATE_READY || player.playbackState == Player.STATE_ENDED)
            .put("buffering", player.playbackState == Player.STATE_BUFFERING)
            .put("ended", player.playbackState == Player.STATE_ENDED)
            .put("playing", player.playWhenReady && player.playbackState != Player.STATE_ENDED && player.playerError == null)
            .put("positionMS", player.currentPosition).put("durationMS", duration)
            .put("unauthorized", unauthorized)
            .put("error", if (unauthorized) "播放会话已失效" else player.playerError?.errorCodeName ?: "")
            .put("videoTracks", trackOptions(C.TRACK_TYPE_VIDEO).size)
            .put("videoLabel", trackOptions(C.TRACK_TYPE_VIDEO).getOrNull(videoOption)?.let { (group, index) ->
                val format = group.getTrackFormat(index)
                if (format.height > 0) "${format.height}p" else trackLabel(C.TRACK_TYPE_VIDEO, videoOption)
            } ?: "")
            .put("audioTracks", trackOptions(C.TRACK_TYPE_AUDIO).size)
            .put("textTracks", trackOptions(C.TRACK_TYPE_TEXT).size)
            .put("audioLabel", trackLabel(C.TRACK_TYPE_AUDIO, audioOption))
            .put("textLabel", trackLabel(C.TRACK_TYPE_TEXT, subtitleOption)))
    }

    @Suppress("DEPRECATION")
    fun fullScreen(enabled: Boolean) {
        val activity = activity ?: return
        if (fullscreen == enabled) return
        fullscreen = enabled
        activity.requestedOrientation = if (enabled) ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE
            else previousOrientation ?: ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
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
        lifecycle?.removeObserver(lifecycleObserver)
        fullScreen(false)
        handler.removeCallbacks(ticker)
        player.release()
        activity?.window?.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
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
        val player = view.player
        when (method) {
            "play" -> {
                if (player.playbackState == Player.STATE_ENDED) player.seekTo(0)
                player.play()
            }
            "pause" -> player.pause()
            "seek" -> player.seekTo(args.optLong("ms"))
            "rate" -> player.setPlaybackSpeed(args.optDouble("rate", 1.0).toFloat())
            "fullscreen" -> view.fullScreen(args.optBoolean("enabled"))
            "quality" -> view.switchTrack(C.TRACK_TYPE_VIDEO)
            "audio" -> view.switchTrack(C.TRACK_TYPE_AUDIO)
            "subtitles" -> view.switchTrack(C.TRACK_TYPE_TEXT)
            "retry" -> view.retry(args)
            "dispose" -> views.remove(id)?.dispose()
            else -> return reply.failure(PluginFailure("NoMethod", method))
        }
        reply.success(null)
    }
}
