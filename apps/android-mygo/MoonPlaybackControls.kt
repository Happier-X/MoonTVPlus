package dev.mygo

import android.content.Context
import android.graphics.Color
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.PopupMenu
import android.widget.TextView
import androidx.media3.common.Player
import androidx.media3.ui.DefaultTimeBar
import androidx.media3.ui.TimeBar

@androidx.annotation.OptIn(androidx.media3.common.util.UnstableApi::class)
internal class MoonPlaybackControls(
    context: Context,
    private val player: Player,
    private val jumpSeconds: Long,
    private val live: () -> Boolean,
    fullscreen: () -> Unit,
    settings: (PopupMenu) -> Unit,
) : LinearLayout(context) {
    private val time = TextView(context)
    private val bar = DefaultTimeBar(context)
    private val row = LinearLayout(context)
    private val rewind = button("−${jumpSeconds}s", "快退 ${jumpSeconds} 秒") { jump(-jumpSeconds) }
    private val play = button("播放") {
        when {
            player.playbackState == Player.STATE_ENDED -> {
                player.seekToDefaultPosition()
                player.play()
            }
            player.playWhenReady -> player.pause()
            else -> player.play()
        }
        refresh()
    }
    private val forward = button("+${jumpSeconds}s", "快进 ${jumpSeconds} 秒") { jump(jumpSeconds) }
    private var menu: PopupMenu? = null
    private val settingsButton = button("设置") { anchor ->
        val popup = PopupMenu(context, anchor)
        settings(popup)
        popup.setOnDismissListener { if (menu === popup) menu = null }
        menu = popup
        popup.show()
    }
    private val full = button("全屏") { fullscreen() }
    private var scrubbing = false
    private val seekable get() = !live() && player.duration > 0 && player.isCurrentMediaItemSeekable &&
        player.isCommandAvailable(Player.COMMAND_SEEK_IN_CURRENT_MEDIA_ITEM)

    init {
        orientation = VERTICAL
        setPadding(dp(6), 0, dp(6), 0)
        setBackgroundColor(0xe6191919.toInt())
        time.setTextColor(Color.WHITE)
        time.setPadding(dp(8), dp(3), dp(8), 0)
        addView(time)
        bar.contentDescription = "播放进度"
        bar.setPlayedColor(0xff4ade80.toInt())
        bar.setScrubberColor(0xff4ade80.toInt())
        addView(bar, LayoutParams(-1, dp(32)))
        bar.addListener(object : TimeBar.OnScrubListener {
            override fun onScrubStart(timeBar: TimeBar, position: Long) {
                scrubbing = true
                showTime(position)
            }

            override fun onScrubMove(timeBar: TimeBar, position: Long) = showTime(position)

            override fun onScrubStop(timeBar: TimeBar, position: Long, canceled: Boolean) {
                scrubbing = false
                if (!canceled && seekable && player.playerError == null) {
                    player.seekTo(position.coerceIn(0L, player.duration))
                }
                refresh()
            }
        })
        addView(row, LayoutParams(-1, -2))
        refresh()
    }

    private fun dp(value: Int) = (value * resources.displayMetrics.density + 0.5f).toInt()

    private fun button(label: String, description: String? = null, click: (Button) -> Unit) =
        Button(context, null, android.R.attr.borderlessButtonStyle).apply {
            text = label
            contentDescription = description
            setTextColor(Color.WHITE)
            setPadding(0, 0, 0, 0)
            minimumWidth = 0
            minWidth = 0
            setOnClickListener { click(this) }
            row.addView(this, LayoutParams(0, dp(48), 1f))
        }

    private fun jump(seconds: Long) {
        if (seekable) player.seekTo((player.currentPosition + seconds * 1000).coerceIn(0L, player.duration))
    }

    private fun clock(ms: Long): String {
        val seconds = ms.coerceAtLeast(0) / 1000
        val tail = "%02d:%02d".format(seconds / 60 % 60, seconds % 60)
        return if (seconds >= 3600) "${seconds / 3600}:$tail" else tail
    }

    private fun showTime(position: Long) {
        val label = when {
            live() -> "直播"
            player.duration > 0 -> "${clock(position)} / ${clock(player.duration)}"
            else -> "${clock(position)} / --:--"
        }
        if (time.text != label) time.text = label
    }

    fun refresh() {
        val error = player.playerError != null
        val canSeek = seekable && !error
        val label = when {
            player.playbackState == Player.STATE_ENDED -> "重播"
            player.playWhenReady -> "暂停"
            else -> "播放"
        }
        if (play.text != label) play.text = label
        play.isEnabled = !error
        play.alpha = if (error) 0.45f else 1f
        rewind.isEnabled = canSeek
        forward.isEnabled = canSeek
        rewind.alpha = if (canSeek) 1f else 0.45f
        forward.alpha = rewind.alpha
        rewind.visibility = if (live()) View.GONE else View.VISIBLE
        forward.visibility = rewind.visibility
        bar.isEnabled = canSeek
        bar.visibility = if (seekable) View.VISIBLE else View.GONE
        if (!scrubbing) {
            showTime(player.currentPosition)
            bar.setDuration(player.duration)
            bar.setPosition(player.currentPosition)
            bar.setBufferedPosition(player.bufferedPosition)
        }
    }

    fun fullscreenChanged(enabled: Boolean) {
        full.text = if (enabled) "退出全屏" else "全屏"
    }

    fun closeMenu() { menu?.dismiss() }
}
