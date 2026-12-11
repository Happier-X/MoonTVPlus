package dev.mygo

import android.content.pm.ActivityInfo
import android.view.WindowInsets
import androidx.activity.ComponentActivity
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import org.json.JSONObject
import java.util.Calendar

class MoonAndroidPlugin : MyGoPlugin {
    private var previousOrientation: Int? = null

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
            "navigateUp" -> return navigateUp(reply)
            "fullscreen" -> setFullscreen(args.optBoolean("enabled"))
            else -> return reply.failure(PluginFailure("NoMethod", method))
        }
        reply.success(null)
    }
}
