package dev.mygo

import android.app.*
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder

// MediaProjection is acquired only after the activity result grants consent
// and this service has entered the foreground. Never restart capture.
internal class MoonProjection : Service() {
    private var owner: MoonRoom? = null
    companion object {
        private const val CHANNEL = "room_projection"
        private const val STOP = "dev.mygo.stopRoomProjection"
        private var waiting: MoonRoom? = null
        private var running: MoonRoom? = null

        fun begin(room: MoonRoom) {
            val context = room.activity
            waiting = room
            context.startForegroundService(Intent(context, MoonProjection::class.java).putExtra("session", room.id))
        }

        fun finish(room: MoonRoom) {
            if (waiting === room) waiting = null
            if (running === room) {
                running = null
                room.activity.stopService(Intent(room.activity, MoonProjection::class.java))
            }
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            running?.takeIf { it.id == intent.getStringExtra("session") }?.stopScreen()
            return START_NOT_STICKY
        }
        val room = waiting?.takeIf { it.id == intent?.getStringExtra("session") }
        if (room == null) {
            if (running == null) stopSelf(startId)
            return START_NOT_STICKY
        }
        waiting = null
        running = room
        owner = room
        runCatching {
            val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            manager.createNotificationChannel(NotificationChannel(CHANNEL, "观影室屏幕共享", NotificationManager.IMPORTANCE_LOW))
            val stop = PendingIntent.getService(this, 0, Intent(this, MoonProjection::class.java)
                .setAction(STOP).putExtra("session", room.id), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            val note = Notification.Builder(this, CHANNEL).setContentTitle("正在共享屏幕")
                .setContentText("点此停止向观影室成员共享").setOngoing(true)
                .setSmallIcon(android.R.drawable.ic_menu_view).setContentIntent(stop).build()
            if (Build.VERSION.SDK_INT >= 29) {
                startForeground(7614, note, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION)
            } else startForeground(7614, note)
            room.startCapture()
        }.onFailure {
            room.stopScreen()
            room.error("系统无法开始屏幕共享")
            stopSelf(startId)
        }
        return START_NOT_STICKY
    }

    override fun onDestroy() {
        if (owner === running) {
            val room = running
            running = null
            room?.stopScreen()
        }
        super.onDestroy()
    }
}
