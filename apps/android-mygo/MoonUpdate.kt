package dev.mygo

import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import androidx.core.content.FileProvider
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.zip.ZipFile

private const val RELEASE_PACKAGE = "com.moontvplus.phone"
private const val RELEASE_CERT = "31cd64c73b826f4cd7be5f9dcec12f9e331aadb4f94841626430d8010b2e7e8d"

private fun ByteArray.hex() = joinToString("") { "%02x".format(it) }

@Suppress("DEPRECATION")
private fun android.content.pm.PackageInfo.buildNumber(): Long =
    if (Build.VERSION.SDK_INT >= 28) longVersionCode else versionCode.toLong()

private val updateExecutor = Executors.newSingleThreadExecutor()

internal fun callMoonUpdate(method: String, args: JSONObject, reply: PluginReply) {
    val activity = PluginHost.activity ?: return reply.failure(PluginFailure("NoActivity"))
    updateExecutor.execute { handleMoonUpdate(activity, method, args, reply) }
}

private fun handleMoonUpdate(activity: android.app.Activity, method: String, args: JSONObject, reply: PluginReply) {
    try {
        require(activity.packageName == RELEASE_PACKAGE) { "当前安装包不支持正式版更新" }
        val pm = activity.packageManager
        val installed = pm.getPackageInfo(RELEASE_PACKAGE, 0).buildNumber()
        val directory = File(activity.cacheDir, "moontvplus-update")
        if (method == "releaseUpdateDevice") {
            reply.success(JSONObject().put("build", installed).put("directory", directory.absolutePath))
            return
        }

        val file = File(args.getString("path")).canonicalFile
        val expectedBuild = args.getLong("versionCode")
        require(file.parentFile == directory.canonicalFile && file.isFile &&
            file.length() == args.getLong("size") && expectedBuild > installed) { "安装包路径、长度或构建号无效" }

        @Suppress("DEPRECATION")
        val info = pm.getPackageArchiveInfo(
            file.path,
            if (Build.VERSION.SDK_INT >= 28) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES
        ) ?: error("Android 无法读取或验证安装包")
        require(info.packageName == RELEASE_PACKAGE &&
            info.versionName == args.getString("version") &&
            info.buildNumber() == expectedBuild) { "安装包的包名、版本或构建号不匹配" }

        @Suppress("DEPRECATION")
        val signers = if (Build.VERSION.SDK_INT >= 28) info.signingInfo?.apkContentsSigners else info.signatures
        require(signers?.size == 1 && MessageDigest.getInstance("SHA-256")
            .digest(signers[0].toByteArray()).hex() == RELEASE_CERT) { "安装包发布证书不匹配" }

        val supported = Build.SUPPORTED_ABIS.toSet()
        val hasNativeLibrary = ZipFile(file).use { zip ->
            zip.entries().asSequence().any { entry ->
                val parts = entry.name.split('/')
                parts.size == 3 && parts[0] == "lib" && parts[1] in supported && parts[2].endsWith(".so")
            }
        }
        require(hasNativeLibrary) { "安装包不支持本机架构" }

        if (method == "releaseUpdateValidate") {
            reply.success(null)
            return
        }

        val digest = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buffer = ByteArray(64 * 1024)
            while (true) {
                val count = input.read(buffer)
                if (count == -1) break
                digest.update(buffer, 0, count)
            }
        }
        require(digest.digest().hex() == args.getString("sha256")) { "安装包 SHA-256 校验失败" }

        activity.runOnUiThread {
            try {
                if (!pm.canRequestPackageInstalls()) {
                    val packageUri = Uri.parse("package:" + activity.packageName)
                    activity.startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, packageUri))
                    reply.success(false)
                } else {
                    val uri = FileProvider.getUriForFile(activity, activity.packageName + ".mygo.files", file)
                    activity.startActivity(Intent(Intent.ACTION_VIEW).apply {
                        setDataAndType(uri, "application/vnd.android.package-archive")
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    })
                    reply.success(true)
                }
            } catch (exception: Exception) {
                reply.failure(PluginFailure("ReleaseUpdate", exception.message ?: "无法打开系统安装器"))
            }
        }
    } catch (exception: Exception) {
        reply.failure(PluginFailure("ReleaseUpdate", exception.message ?: "安装包处理失败"))
    }
}
