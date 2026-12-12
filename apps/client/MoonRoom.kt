package dev.mygo

import android.Manifest
import android.app.Activity
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.projection.MediaProjection
import android.media.projection.MediaProjectionManager
import android.os.Handler
import android.os.Looper
import android.view.View
import androidx.activity.ComponentActivity
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import org.json.JSONObject
import org.webrtc.*

internal class MoonRoomHost {
    private var current: MoonRoom? = null

    init {
        PluginHost.registerView("moonScreen") { context, _, args ->
            val room = current
            if (room == null || room.id != args.optString("session")) View(context)
            else runCatching { room.renderer(context) }.getOrElse {
                room.error("无法创建共享画面")
                View(context)
            }
        }
    }

    fun call(args: JSONObject) {
        val id = args.getString("session")
        val op = args.getString("op")
        if (op == "join") {
            current?.close()
            current = MoonRoom(id, PluginHost.activity as ComponentActivity)
            return
        }
        val room = current?.takeIf { it.id == id } ?: return
        if (op == "close") {
            current = null
            room.close()
        } else room.command(op, args)
    }
}

internal class MoonRoom(val id: String, val activity: ComponentActivity) : DefaultLifecycleObserver {
    val main = Handler(Looper.getMainLooper())
    @Volatile private var closed = false
    private val initialized = lazy {
        PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(activity.applicationContext)
            .createInitializationOptions())
        PeerConnectionFactory.builder()
            .setVideoEncoderFactory(DefaultVideoEncoderFactory(egl.eglBaseContext, true, true))
            .setVideoDecoderFactory(DefaultVideoDecoderFactory(egl.eglBaseContext))
            .createPeerConnectionFactory()
    }
    private val graphics = lazy { EglBase.create() }
    private val egl by graphics
    val factory by initialized
    private val peers = mutableMapOf<String, MoonPeer>()
    private var listeners = emptyList<String>()
    private val relay = MoonVoice(this)
    private var voiceSource: AudioSource? = null
    var audio: AudioTrack? = null
        private set
    private var listening = false
    private var micRequest: ActivityResultLauncher<String>? = null
    private var screenRequest: ActivityResultLauncher<Intent>? = null
    private var permission: Intent? = null
    private var source: VideoSource? = null
    private var helper: SurfaceTextureHelper? = null
    private var capture: ScreenCapturerAndroid? = null
    var video: VideoTrack? = null
        private set
    private var sink: SurfaceViewRenderer? = null
    private var remote: VideoTrack? = null

    init { activity.lifecycle.addObserver(this) }

    fun send(event: String, data: JSONObject = JSONObject()) {
        if (!closed) PluginHost.emit("moonandroid", "roomMedia",
            JSONObject().put("session", id).put("event", event).put("data", data))
    }

    fun error(message: String) = send("error", JSONObject().put("message", message))

    fun command(op: String, args: JSONObject) {
        if (closed) return
        when (op) {
            "members" -> {
                val a = args.getJSONArray("members")
                val next = List(a.length()) { a.getString(it) }
                peers.filterValues { it.user !in next }.keys.toList().forEach { peers.remove(it)?.close() }
                val added = next - listeners.toSet()
                listeners = next
                if (audio != null) added.forEach { peer("voice", it).offer() }
            }
            "listen" -> listening = true
            "mute" -> {
                listening = false
                stopMic()
                relay.close()
            }
            "mic" -> microphone(args.optBoolean("relay"))
            "stopMic" -> stopMic()
            "share" -> requestScreen()
            "stopScreen" -> stopScreen()
            "signal" -> {
                val event = args.getString("event")
                val data = args.getJSONObject("data")
                val user = data.getString("userId")
                if (user !in listeners) return
                val kind = event.substringBefore(':')
                val action = event.substringAfter(':')
                if (kind == "voice" && !listening) return
                when (event) {
                    "voice:audio-chunk" -> relay.play(data)
                    "screen:viewer-ready" -> if (video != null) {
                        peers.remove("screen:$user")?.close()
                        peer("screen", user).offer()
                    }
                    else -> peer(kind, user).receive(action, data)
                }
            }
        }
    }

    private fun peer(kind: String, user: String) =
        peers.getOrPut("$kind:$user") { MoonPeer(this, kind, user) }

    private fun drop(kind: String) {
        peers.filterValues { it.kind == kind }.keys.toList().forEach { peers.remove(it)?.close() }
    }

    private fun microphone(useRelay: Boolean) {
        if (micRequest != null) return
        fun granted(ok: Boolean) {
            micRequest?.unregister()
            micRequest = null
            if (closed) return
            if (!ok || !listening || !activity.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
                error("未获麦克风授权或应用已退到后台")
                send("micOff")
                return
            }
            runCatching {
                if (useRelay) relay.start() else {
                    voiceSource = factory.createAudioSource(MediaConstraints())
                    audio = checkNotNull(factory.createAudioTrack("mic", voiceSource))
                    listeners.forEach { peer("voice", it).offer() }
                }
                send("micOn")
            }.onFailure {
                stopMic()
                error("麦克风不可用")
            }
        }
        if (activity.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            granted(true)
        } else {
            micRequest = activity.activityResultRegistry.register("moon-mic-$id", ActivityResultContracts.RequestPermission(), ::granted)
            micRequest?.launch(Manifest.permission.RECORD_AUDIO)
        }
    }

    fun stopMic() {
        micRequest?.unregister()
        micRequest = null
        relay.stop()
        audio?.setEnabled(false)
        if (listening && !closed) {
            peers.filterValues { it.kind == "voice" }.forEach { (key, peer) ->
                runCatching { peer.detachMic() }.onFailure { peers.remove(key)?.close() }
            }
        } else {
            drop("voice")
        }
        audio?.dispose()
        audio = null
        voiceSource?.dispose()
        voiceSource = null
        send("micOff")
    }

    private fun requestScreen() {
        if (screenRequest != null || capture != null || permission != null) return
        val manager = activity.getSystemService(Context.MEDIA_PROJECTION_SERVICE) as MediaProjectionManager
        screenRequest = activity.activityResultRegistry.register("moon-screen-$id", ActivityResultContracts.StartActivityForResult()) { result ->
            screenRequest?.unregister()
            screenRequest = null
            if (closed) return@register
            if (result.resultCode != Activity.RESULT_OK || result.data == null) {
                error("已取消屏幕共享")
                send("screenOff")
                return@register
            }
            permission = result.data
            runCatching { MoonProjection.begin(this) }.onFailure {
                stopScreen()
                error("系统禁止启动共享服务")
            }
        }
        screenRequest?.launch(manager.createScreenCaptureIntent())
    }

    fun startCapture() {
        check(!closed)
        val consent = checkNotNull(permission)
        permission = null
        val capturer = ScreenCapturerAndroid(consent, object : MediaProjection.Callback() {
            override fun onStop() { main.post { if (capture != null) stopScreen() } }
        })
        capture = capturer
        val stream = factory.createVideoSource(true)
        source = stream
        helper = SurfaceTextureHelper.create("MoonCapture", egl.eglBaseContext)
        capturer.initialize(checkNotNull(helper), activity.applicationContext, stream.capturerObserver)
        val d = activity.resources.displayMetrics
        val scale = minOf(1.0, 1280.0 / maxOf(d.widthPixels, d.heightPixels))
        capturer.startCapture((d.widthPixels * scale).toInt() and -2, (d.heightPixels * scale).toInt() and -2, 20)
        video = checkNotNull(factory.createVideoTrack("screen", stream))
        send("screenOn")
    }

    fun renderer(context: Context): View {
        val next = SurfaceViewRenderer(context)
        next.init(egl.eglBaseContext, null)
        next.setScalingType(RendererCommon.ScalingType.SCALE_ASPECT_FIT)
        sink?.let { remote?.removeSink(it); it.release() }
        sink = next
        remote?.addSink(next)
        return next
    }

    fun display(track: VideoTrack) {
        sink?.let { remote?.removeSink(it); track.addSink(it) }
        remote = track
    }

    fun stopScreen() {
        screenRequest?.unregister()
        screenRequest = null
        permission = null
        sink?.let { remote?.removeSink(it); it.release() }
        remote = null
        sink = null
        drop("screen")
        val capturer = capture
        capture = null
        runCatching { capturer?.stopCapture() }
        capturer?.dispose()
        video?.dispose()
        video = null
        source?.dispose()
        source = null
        helper?.dispose()
        helper = null
        MoonProjection.finish(this)
        send("screenOff")
    }

    override fun onStop(owner: LifecycleOwner) { stopMic() }
    override fun onDestroy(owner: LifecycleOwner) { close() }

    fun close() {
        if (closed) return
        closed = true
        activity.lifecycle.removeObserver(this)
        stopMic()
        relay.close()
        stopScreen()
        if (initialized.isInitialized()) factory.dispose()
        if (graphics.isInitialized()) egl.release()
    }
}
