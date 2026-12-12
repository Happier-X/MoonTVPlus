package dev.mygo

import android.graphics.Canvas
import android.graphics.ColorFilter
import android.graphics.Matrix
import android.graphics.Paint
import android.graphics.PixelFormat
import android.graphics.RectF
import android.graphics.drawable.Drawable
import android.media.MediaPlayer
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.view.TextureView
import android.view.ViewGroup
import io.github.peerless2012.ass.Ass
import io.github.peerless2012.ass.AssRender
import io.github.peerless2012.ass.AssTex
import io.github.peerless2012.ass.AssTexType
import io.github.peerless2012.ass.AssTrack
import java.io.File
import kotlin.math.roundToInt

/** Draw on the native video layer. The Go sibling retains controls and touches.
 * A single worker owns libass. Only one sample may be outstanding at a time. */
internal class MoonAss(
    private val view: TextureView,
    private val player: MediaPlayer,
    private val report: (Boolean) -> Unit
) : Drawable() {
    private val parent = view.parent as ViewGroup
    private val main = Handler(Looper.getMainLooper())
    private val thread = HandlerThread("moon-ass").apply { start() }
    private val worker = Handler(thread.looper)
    private val paint = Paint(Paint.FILTER_BITMAP_FLAG)
    private val rectangle = RectF()
    private val matrix = Matrix()
    private var images: Array<AssTex>? = null
    private var library: Ass? = null
    private var track: AssTrack? = null
    private var renderer: AssRender? = null
    private var lastTime = Long.MIN_VALUE
    private var frameW = 0
    private var frameH = 0
    private var videoW = 0
    private var videoH = 0
    private var stopped = false
    var delay = 0L

    fun start(script: String) {
        worker.post {
            try {
                val data = script.trimStart('\uFEFF').toByteArray(Charsets.UTF_8)
                require(data.size in 1..2097152)
                val lib = Ass()
                library = lib
                val t = lib.createTrack()
                track = t
                t.readBuffer(data)
                check(!t.getEvents().isNullOrEmpty())
                // Android's font directory is not the same on all vendors.
                // Register installed fallbacks without downloading any font.
                for (name in listOf("Roboto-Regular.ttf", "NotoSansCJK-Regular.ttc")) {
                    val file = File("/system/fonts", name)
                    if (file.isFile && file.length() in 1..25165824L) lib.addFont(name, file.readBytes())
                }
                val r = lib.createRender()
                renderer = r
                r.setCacheLimit(1024, 24)
                r.setTrack(t)
                main.post {
                    if (!stopped) {
                        parent.overlay.add(this)
                        report(true)
                        sample.run()
                    }
                }
            } catch (_: Throwable) { main.post { if (!stopped) report(false) } }
        }
    }

    private val sample = object : Runnable {
        override fun run() {
            if (stopped) return
            if (!view.isShown || !view.isAvailable || view.width < 8 || view.height < 8) {
                main.postDelayed(this, 200)
                return
            }
            try {
                // Use the player's actual letterboxed rectangle, including
                // any layout change on rotation, PiP or inline/fullscreen.
                rectangle.set(0f, 0f, view.width.toFloat(), view.height.toFloat())
                view.getTransform(matrix).mapRect(rectangle)
                rectangle.offset(view.x, view.y)
                setBounds(rectangle.left.roundToInt(), rectangle.top.roundToInt(),
                    rectangle.right.roundToInt(), rectangle.bottom.roundToInt())
                val scale = minOf(1f, 1920f / maxOf(1, bounds.width(), bounds.height()))
                val w = (bounds.width()*scale).roundToInt().coerceAtLeast(1)
                val h = (bounds.height()*scale).roundToInt().coerceAtLeast(1)
                val vw = player.videoWidth
                val vh = player.videoHeight
                val time = player.currentPosition.toLong() - delay
                val resize = w != frameW || h != frameH || vw != videoW || vh != videoH
                if (!resize && time == lastTime) {
                    main.postDelayed(this, 65)
                    return
                }
                lastTime = time
                worker.post {
                    try {
                        val r = checkNotNull(renderer)
                        if (resize) {
                            r.setStorageSize(vw.coerceAtLeast(1), vh.coerceAtLeast(1))
                            r.setFrameSize(w, h)
                        }
                        val frame = if (time < 0) null else r.renderFrame(time, AssTexType.BITMAP_RGBA)
                        main.post {
                            if (!stopped) {
                                videoW = vw
                                videoH = vh
                                frameW = w
                                frameH = h
                                if (frame == null || frame.changed != 0) {
                                    images = frame?.images
                                    invalidateSelf()
                                }
                                main.postDelayed(this, 33)
                            }
                        }
                    } catch (_: Throwable) { main.post { if (!stopped) report(false) } }
                }
            } catch (_: Throwable) { report(false) }
        }
    }

    override fun draw(canvas: Canvas) {
        val layers = images ?: return
        if (frameW <= 0 || frameH <= 0) return
        val saved = canvas.save()
        canvas.clipRect(bounds)
        canvas.translate(bounds.left.toFloat(), bounds.top.toFloat())
        canvas.scale(bounds.width().toFloat()/frameW, bounds.height().toFloat()/frameH)
        for (layer in layers) {
            val bitmap = layer.bitmap ?: continue
            canvas.drawBitmap(bitmap, layer.x.toFloat(), layer.y.toFloat(), paint)
        }
        canvas.restoreToCount(saved)
    }

    fun close() {
        if (stopped) return
        stopped = true
        main.removeCallbacks(sample)
        parent.overlay.remove(this)
        images = null
        worker.post {
            runCatching { renderer?.release() }
            runCatching { track?.release() }
            runCatching { library?.release() }
            thread.quitSafely()
        }
    }

    override fun setAlpha(alpha: Int) { paint.alpha = alpha }
    override fun setColorFilter(filter: ColorFilter?) { paint.colorFilter = filter }
    @Deprecated("Drawable")
    override fun getOpacity() = PixelFormat.TRANSLUCENT
}
