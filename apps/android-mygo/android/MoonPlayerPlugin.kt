package dev.mygo

import android.content.Context
import android.os.Handler
import android.os.Looper
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.PlaybackParameters
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.HttpDataSource
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.ui.PlayerView
import androidx.media3.ui.TrackSelectionDialogBuilder
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.OkHttpClient
import org.json.JSONObject
import java.io.IOException

@UnstableApi
private class MoonPlayer(context: Context, private val id: Long, args: JSONObject) {
    private val site = args.optString("site").toHttpUrlOrNull()
    private val secureMedia = args.getString("source").toHttpUrlOrNull()?.isHttps == true
    private val token = args.optString("token")
    private val http = OkHttpClient.Builder().addInterceptor { chain ->
        if (secureMedia && !chain.request().url.isHttps) {
            throw IOException("HTTPS playback requires HTTPS media segments")
        }
        chain.proceed(chain.request())
    }.addNetworkInterceptor { chain ->
        val request = chain.request()
        val target = request.url
        val headers = request.newBuilder().removeHeader("Authorization").removeHeader("Cookie")
        if (site != null && target.scheme == site.scheme && target.host == site.host &&
            target.port == site.port && token.isNotEmpty()) {
            headers.header("Authorization", "Bearer $token").header("Cookie", "auth=$token")
        }
        chain.proceed(headers.build())
    }.followSslRedirects(false).build()
    private val introMs = args.optLong("introMs").coerceAtLeast(0)
    private val outroMs = args.optLong("outroMs").coerceAtLeast(0)
    private var introHandled = false
    private var outroHandled = false
    val player = ExoPlayer.Builder(context)
        .setSeekBackIncrementMs(args.optLong("seekMs", 10000))
        .setSeekForwardIncrementMs(args.optLong("seekMs", 10000))
        .setMediaSourceFactory(DefaultMediaSourceFactory(OkHttpDataSource.Factory(http)))
        .build()
    val view = PlayerView(context).apply {
        useController = true
        player = this@MoonPlayer.player
    }
    private var ready = false
    private var error = ""
    private var unauthorized = false
    private val handler = Handler(Looper.getMainLooper())
    private val ticker = object : Runnable {
        override fun run() {
            skipBoundaries()
            send()
            handler.postDelayed(this, 500)
        }
    }

    init {
        player.addListener(object : Player.Listener {
            override fun onPlaybackStateChanged(state: Int) {
                if (state == Player.STATE_READY) ready = true
                send()
            }
            override fun onIsPlayingChanged(isPlaying: Boolean) = send()
            override fun onPlayerError(failure: PlaybackException) {
                unauthorized = generateSequence(failure.cause) { it.cause }
                    .filterIsInstance<HttpDataSource.InvalidResponseCodeException>()
                    .any { it.responseCode == 401 && it.dataSpec.uri.toString().toHttpUrlOrNull()?.let { url ->
                        site != null && url.scheme == site.scheme && url.host == site.host && url.port == site.port
                    } == true }
                error = if (unauthorized) "播放会话已失效" else failure.errorCodeName
                send()
            }
        })
        val item = MediaItem.Builder().setUri(args.getString("source"))
        if (args.optBoolean("hls")) item.setMimeType(MimeTypes.APPLICATION_M3U8)
        player.setMediaItem(item.build(), args.optLong("positionMs").coerceAtLeast(0))
        player.playbackParameters = PlaybackParameters(args.optDouble("rate", 1.0).toFloat())
        player.playWhenReady = true
        player.prepare()
        handler.post(ticker)
    }

    private fun skipBoundaries() {
        val duration = player.duration
        if (!player.isPlaying || player.isCurrentMediaItemLive || duration <= 0) return
        val position = player.currentPosition
        if (!introHandled) {
            introHandled = true
            if (introMs in 1 until duration && position < introMs) {
                player.seekTo(introMs)
                return
            }
        }
        if (!outroHandled && outroMs in 1 until duration && position >= duration - outroMs) {
            outroHandled = true
            player.seekTo(duration)
        }
    }

    fun send() {
        PluginHost.emit("moonplayer", "state", JSONObject()
            .put("id", id)
            .put("ready", ready)
            .put("playing", player.isPlaying)
            .put("ended", player.playbackState == Player.STATE_ENDED)
            .put("positionMs", player.currentPosition)
            .put("durationMs", if (player.duration == C.TIME_UNSET) 0 else player.duration)
            .put("unauthorized", unauthorized)
            .put("audio", player.currentTracks.isTypeSupported(C.TRACK_TYPE_AUDIO))
            .put("text", player.currentTracks.isTypeSupported(C.TRACK_TYPE_TEXT))
            .put("video", player.currentTracks.isTypeSupported(C.TRACK_TYPE_VIDEO))
            .put("error", error))
    }

    private var fullscreen = false

    fun setFullscreen(value: Boolean) {
        val window = PluginHost.activity?.window ?: return
        val controller = WindowCompat.getInsetsController(window, window.decorView)
        fullscreen = value
        if (value) {
            controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            controller.hide(WindowInsetsCompat.Type.systemBars())
        } else {
            controller.show(WindowInsetsCompat.Type.systemBars())
        }
    }

    fun chooseTracks(type: Int, title: String) {
        val activity = PluginHost.activity ?: return
        if (player.currentTracks.isTypeSupported(type)) {
            TrackSelectionDialogBuilder(activity, title, player, type)
                .setShowDisableOption(type == C.TRACK_TYPE_TEXT)
                .build().show()
        }
    }

    fun close() {
        if (fullscreen) setFullscreen(false)
        handler.removeCallbacks(ticker)
        view.player = null
        player.release()
        http.dispatcher.cancelAll()
        http.connectionPool.evictAll()
    }
}

@UnstableApi
class MoonPlayerPlugin : MyGoPlugin {
    private val players = mutableMapOf<Long, MoonPlayer>()

    init {
        PluginHost.registerView("moonplayer") { context, id, args ->
            MoonPlayer(context, id, args).also { players[id] = it }.view
        }
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val id = args.optLong("id")
        val entry = players[id]
        if (entry == null) {
            reply.failure(PluginFailure("NoView"))
            return
        }
        when (method) {
            "play" -> {
                if (entry.player.playbackState == Player.STATE_ENDED) entry.player.seekToDefaultPosition()
                entry.player.play()
            }
            "pause" -> entry.player.pause()
            "seek" -> entry.player.seekTo(args.optLong("ms"))
            "rate" -> entry.player.playbackParameters = PlaybackParameters(args.optDouble("rate", 1.0).toFloat())
            "audio" -> entry.chooseTracks(C.TRACK_TYPE_AUDIO, "音轨")
            "text" -> entry.chooseTracks(C.TRACK_TYPE_TEXT, "字幕")
            "video" -> entry.chooseTracks(C.TRACK_TYPE_VIDEO, "画质")
            "fullscreen" -> entry.setFullscreen(args.optBoolean("enabled"))
            "dispose" -> players.remove(id)?.close()
            else -> {
                reply.failure(PluginFailure("NoMethod", method))
                return
            }
        }
        reply.success(null)
    }
}
