package dev.mygo

import android.annotation.TargetApi
import android.graphics.RenderEffect
import android.graphics.RuntimeShader
import android.view.View
import java.util.WeakHashMap

/** Edge-limited sharpening on the existing hardware layer, no CPU readback. */
@TargetApi(33)
internal object MoonVideoEffect {
    private val applied = WeakHashMap<View, Int>()

    // Sharpen luminance only. Attenuate flat regions and restrict overshoot
    // to limit halos at animation outlines. The texture retains its size.
    private const val source = """
        uniform shader video;
        uniform float strength;
        half4 main(float2 p) {
            half4 c = video.eval(p);
            half3 n = video.eval(p - float2(0,1)).rgb;
            half3 s = video.eval(p + float2(0,1)).rgb;
            half3 e = video.eval(p + float2(1,0)).rgb;
            half3 w = video.eval(p - float2(1,0)).rgb;
            float3 l = float3(0.2126,0.7152,0.0722);
            float y = dot(float3(c.rgb),l);
            float dy = y - dot(float3(n+s+e+w)*0.25,l);
            float gain = strength * smoothstep(0.008,0.075,abs(dy));
            float delta = clamp(dy*gain,-0.065,0.065);
            float3 rgb = clamp(float3(c.rgb)+float3(delta),float3(0.0),float3(c.a));
            return half4(half3(rgb),c.a);
        }
    """

    fun apply(view: View, level: Int): Int {
        if (!view.isHardwareAccelerated) return -1
        if (level < 0) return applied[view] ?: 0
        require(level in 0..2)
        val effect = if (level == 0) null else {
            val shader = RuntimeShader(source)
            shader.setFloatUniform("strength", if (level == 1) 0.38f else 0.72f)
            RenderEffect.createRuntimeShaderEffect(shader, "video")
        }
        view.setRenderEffect(effect)
        applied[view] = level
        return level
    }
}
