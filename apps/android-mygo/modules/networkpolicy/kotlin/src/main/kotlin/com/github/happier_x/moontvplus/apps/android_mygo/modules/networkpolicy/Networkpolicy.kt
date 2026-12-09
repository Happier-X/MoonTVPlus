package com.github.happier_x.moontvplus.apps.android_mygo.modules.networkpolicy

import android.security.NetworkSecurityPolicy

fun makePolicy(): Policy = AndroidPolicy()

private class AndroidPolicy : Policy {
    override fun cleartextPermitted(host: String): Boolean =
        NetworkSecurityPolicy.getInstance().isCleartextTrafficPermitted(host)
}
