package dev.mygo

import android.media.MediaPlayer
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.view.Surface
import android.view.TextureView
import android.view.View
import org.json.JSONObject

/** The official player owns playback, seek, size callbacks and the TextureView.
 * Bind only the visible, ready player selected by the buffering bridge. */
internal class MoonRender(
    val key: Int,
    private val view: TextureView,
    private val player: MediaPlayer
) : View.OnAttachStateChangeListener {
    private var upscale: MoonUpscale? = null
    private var subtitles: MoonAss? = null
    private var gpuSeq = 0
    private var subSeq = 0
    private var delaySeq = 0
    private var offset = 0L
    var closed = false
        private set

    init { view.addOnAttachStateChangeListener(this) }

    private fun report(kind: String, seq: Int, result: String) {
        if (!closed) PluginHost.emit("moonandroid", "renderState",
            JSONObject().put("key", key).put("seq", seq).put("kind", kind).put("result", result))
    }

    fun apply(args: JSONObject): Boolean {
        if (closed || args.optInt("key") != key) return false
        val seq = args.getInt("seq")
        when (args.getString("kind")) {
            "delay" -> if (seq > delaySeq) {
                delaySeq = seq
                offset = args.getLong("delay").coerceIn(-60000L, 60000L)
                subtitles?.delay = offset
            }
            "ass" -> if (seq > subSeq) {
                subSeq = seq
                subtitles?.close()
                subtitles = null
                val script = args.optString("script")
                if (script.isEmpty()) return true
                val renderer = MoonAss(view, player) { ok ->
                    if (seq == subSeq && !closed) {
                        if (!ok) {
                            subtitles?.close()
                            subtitles = null
                        }
                        report("ass", seq, if (ok) "ready" else "fallback")
                    }
                }
                subtitles = renderer
                renderer.delay = offset
                renderer.start(script)
            }
            "gpu" -> if (seq > gpuSeq) {
                gpuSeq = seq
                val mode = args.optString("mode")
                val start: () -> Unit = {
                    if (!closed && gpuSeq == seq) {
                        val w = runCatching { player.videoWidth }.getOrDefault(0)
                        val h = runCatching { player.videoHeight }.getOrDefault(0)
                        val limit = if (mode == "S") 1280*720 else 960*540
                        when {
                            mode.isEmpty() -> report("gpu", seq, "off")
                            mode != "S" && mode != "M" -> report("gpu", seq, "fallback")
                            w <= 0 || h <= 0 || w.toLong()*h > limit || maxOf(w,h) > 1920 ->
                                report("gpu", seq, "size")
                            !view.isAvailable || !view.isHardwareAccelerated -> report("gpu", seq, "fallback")
                            else -> {
                                val pipe = MoonUpscale(view, player, w, h) { result ->
                                    if (!closed && seq == gpuSeq) report("gpu", seq, result)
                                }
                                upscale = pipe
                                pipe.start(mode)
                            }
                        }
                    }
                }
                val old = upscale
                if (old == null) start() else old.stop(start)
            }
            else -> return false
        }
        return true
    }

    fun close() {
        if (closed) return
        closed = true
        view.removeOnAttachStateChangeListener(this)
        upscale?.stop {}
        upscale = null
        subtitles?.close()
        subtitles = null
    }
    override fun onViewAttachedToWindow(v: View) {}
    override fun onViewDetachedFromWindow(v: View) = close()
}

private class MoonUpscale(
    private val view: TextureView, private val player: MediaPlayer,
    private val width: Int, private val height: Int, private val report: (String) -> Unit
) {
    private val main = Handler(Looper.getMainLooper())
    private val thread = HandlerThread("moon-cnn").apply { start() }
    private val worker = Handler(thread.looper)
    private val output = view.surfaceTexture
    private var gpu: MoonGpu? = null
    private var redirected = false
    private var released = false
    private val pending = mutableListOf<() -> Unit>()
    @Volatile private var closing = false
    @Volatile private var lastFrame = 0L
    private var slow = 0
    private var connected = false
    private var frameWaiting = false
    private val watchdog = object : Runnable {
        override fun run() {
            if (closing) return
            val healthy = runCatching {
                view.isAttachedToWindow && view.surfaceTexture === output &&
                player.videoWidth == width && player.videoHeight == height &&
                (!player.isPlaying || now() - lastFrame < 4000)
            }.getOrDefault(false)
            if (!healthy) fail() else main.postDelayed(this, 1000)
        }
    }
    private fun now() = android.os.SystemClock.uptimeMillis()
    private fun fail() {
        if (!closing) stop { report("fallback") }
    }
    private fun draw() {
        if (closing) return
        if (!connected) {
            frameWaiting = true
            return
        }
        val start = now()
        try {
            gpu!!.render()
            if (lastFrame == 0L) main.post { if (!closing) report("ready") }
            lastFrame = now()
            slow = if (lastFrame-start > 80) slow+1 else 0
            if (slow >= 8) main.post { fail() }
        } catch (_: Throwable) {
            main.post { fail() }
        }
    }

    fun start(mode: String) {
        worker.post {
            try {
                val gl = MoonGpu(width, height)
                gpu = gl
                val source = gl.prepare(mode) { draw() }
                main.post redirect@{
                    if (closing) return@redirect
                    val target = output
                    if (target == null || view.surfaceTexture !== target || !view.isAttachedToWindow) {
                        fail()
                        return@redirect
                    }
                    try {
                        player.setSurface(source)
                        redirected = true
                        worker.post {
                            if (!closing) runCatching {
                                gl.connect(target)
                                connected = true
                                if (frameWaiting) draw()
                            }.onFailure { main.post { fail() } }
                        }
                        main.postDelayed(watchdog, 4000)
                    } catch (_: Throwable) { fail() }
                }
            } catch (_: Throwable) { main.post { fail() } }
        }
    }

    // Release EGL's window before reconnecting MediaPlayer. A newer request
    // waits for this callback, so two producers never contend for the surface.
    fun stop(done: () -> Unit) {
        if (released) return done()
        pending.add(done)
        if (closing) return
        closing = true
        main.removeCallbacks(watchdog)
        if (redirected && view.surfaceTexture === output) runCatching { player.setSurface(null) }
        worker.post {
            runCatching { gpu?.close() }
            gpu = null
            main.post {
                if (redirected && output != null && view.isAttachedToWindow && view.surfaceTexture === output) {
                    runCatching {
                        val direct = Surface(output)
                        try { player.setSurface(direct) } finally { direct.release() }
                    }
                }
                released = true
                pending.toList().forEach { it() }
                pending.clear()
            }
            thread.quitSafely()
        }
    }
}
