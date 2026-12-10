package dev.mygo

import android.content.pm.ActivityInfo
import android.view.WindowInsets
import android.view.WindowInsetsController
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import org.json.JSONObject
import java.util.Calendar

class MoonAndroidPlugin : MyGoPlugin {
    private var previousOrientation: Int? = null
    private var navigationActivity: ComponentActivity? = null
    private var navigationCallback: OnBackPressedCallback? = null

    private fun attachNavigation() {
        val activity = PluginHost.activity as? ComponentActivity ?: return
        if (activity === navigationActivity) return
        navigationCallback?.remove()
        val callback = object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                PluginHost.emit("moonandroid", "back", null)
            }
        }
        activity.onBackPressedDispatcher.addCallback(activity, callback)
        activity.lifecycle.addObserver(object : DefaultLifecycleObserver {
            override fun onDestroy(owner: LifecycleOwner) {
                if (navigationActivity === activity) {
                    navigationActivity = null
                    navigationCallback = null
                    previousOrientation = null
                }
            }
        })
        navigationActivity = activity
        navigationCallback = callback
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
                    it.systemBarsBehavior = WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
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
            "attachNavigation" -> attachNavigation()
            "background" -> PluginHost.activity?.moveTaskToBack(true)
            "fullscreen" -> setFullscreen(args.optBoolean("enabled"))
            else -> return reply.failure(PluginFailure("NoMethod", method))
        }
        reply.success(null)
    }
}
