package dev.mygo

import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Base64

/** Pure Kotlin pass graph. No GL calls or large allocations until the budget is checked. */
internal class MoonAnime(width: Int, height: Int, val mode: String, scale2: Int) {
    data class Size(val w: Int, val h: Int) {
        val pixels get() = w.toLong() * h
    }
    class Pass(val label: String, val shader: String, val inputs: List<Int>, val target: Int,
               val encoded: String? = null) {
        fun weights(): FloatArray? {
            val data = Base64.getDecoder().decode(encoded ?: return null)
            return FloatArray(data.size/4).also {
                ByteBuffer.wrap(data).order(ByteOrder.LITTLE_ENDIAN).asFloatBuffer().get(it)
            }
        }
    }

    private val native = Size(width, height)
    val light = mode == "S" || mode == "M"
    val output = Size(width * scale2 / 2, height * scale2 / 2)
    val textures = mutableListOf(native)
    val passes = mutableListOf<Pass>()
    val last: Int
    // Include the decoded external buffer and three window buffers.
    val bytes: Long get() = textures.sumOf { it.pixels * 8 } + native.pixels * 4 + output.pixels * 12
    private val free = mutableSetOf<Int>()

    private fun pass(name: String, code: String, src: List<Int>, size: Size, data: String? = null): Int {
        val dst = free.firstOrNull { textures[it] == size } ?: textures.size.also { textures.add(size) }
        free.remove(dst)
        check(dst !in src && src.none { it in free })
        passes.add(Pass(name, code, src, dst, data))
        return dst
    }

    private fun cnn(input: Int, name: String, layers: List<MoonWeights.Layer>): Int {
        val size = textures[input]
        val upscale = "x2" in name
        val channels = if (layers.size == 17) 2 else 1
        val heads = if (channels == 2 && upscale) 3 else 1
        val features = mutableListOf<Int>()
        fun run(i: Int, src: List<Int>): Int {
            val layer = layers[i]
            return pass("$name/$i", layer.shader, src, size, layer.data)
        }
        for (i in 0 until layers.size-heads step channels) {
            val src = if (i == 0) listOf(input) else features.takeLast(channels)
            repeat(channels) { features.add(run(i+it, src)) }
        }
        // Restore VL skips its first pair in the final 1x1 convolution.
        val merge = features.takeLast(channels*7)
        val residual = List(heads) { run(features.size+it, merge) }
        free.addAll(features)
        val out = if (upscale) Size(size.w*2, size.h*2) else size
        val shader = when {
            !upscale -> OVERLAY
            heads == 3 -> SHUFFLE_RGB
            else -> SHUFFLE_Y
        }
        val result = pass("$name/overlay", shader, listOf(input)+residual, out)
        free.addAll(residual)
        free.add(input)
        return result
    }

    private fun preset(): Int {
        val x = pass("maxX", MAX_X, listOf(0), native)
        val y = pass("maxY", MAX_Y, listOf(x), native)
        free.add(x)
        var image = pass("clamp", CLAMP, listOf(0, y), native)
        free.add(y)
        // Presets in anime4k-webgpu 1.0.0. AA restores before resizing,
        // BB and CA restore after it. The last x2 stage runs only above 2.4x.
        if (mode.startsWith("A")) image = cnn(image, "CNNVL", MoonWeights.CNNVL)
        if (mode.startsWith("B")) image = cnn(image, "CNNSoftVL", MoonWeights.CNNSoftVL)
        image = if (mode.startsWith("C")) cnn(image, "DenoiseCNNx2VL", MoonWeights.DenoiseCNNx2VL)
                else cnn(image, "CNNx2VL", MoonWeights.CNNx2VL)
        if (mode == "AA") image = cnn(image, "CNNM", MoonWeights.CNNM)
        val second = output.w*5 > native.w*12 && output.h*5 > native.h*12
        val intermediate = if (second) Size((output.w+1)/2, (output.h+1)/2) else output
        if (textures[image] != intermediate) {
            val old = image
            image = pass("downscale", RESIZE, listOf(old), intermediate)
            free.add(old)
        }
        if (mode == "BB") image = cnn(image, "CNNSoftM", MoonWeights.CNNSoftM)
        if (mode == "CA") image = cnn(image, "CNNM", MoonWeights.CNNM)
        if (second) image = cnn(image, "CNNx2M", MoonWeights.CNNx2M)
        // For an odd 3x target WebGPU's canvas samples the rounded-up image.
        return image
    }

    private fun compact(): Int {
        val layers = if (mode == "M") MoonCnnShaders.M else MoonCnnShaders.S
        val features = mutableListOf<Int>()
        for ((i, shader) in layers.withIndex()) {
            val final = i == layers.lastIndex
            val inputs = when {
                final -> listOf(0, features.last())
                i == 7 -> features.toList()
                else -> listOf(features.lastOrNull() ?: 0)
            }
            features.add(pass("$mode/$i", shader, inputs, if (final) output else native))
        }
        return features.last()
    }

    init {
        require(width in 4..1920 && height in 4..1920)
        require(if (light) scale2 == 4 else mode in MODES && scale2 in SCALES)
        last = if (light) compact() else preset()
    }

    fun fits(maxSide: Int, units: Int, budget: Long): Boolean =
        bytes <= budget && textures.all { it.w <= maxSide && it.h <= maxSide } &&
            passes.all { it.inputs.size <= units }

    companion object {
        val MODES = setOf("A", "B", "C", "AA", "BB", "CA")
        val SCALES = setOf(3, 4, 6, 8)
        private const val HEADER = """#version 300 es
precision highp float;
precision highp int;
precision highp sampler2D;
uniform sampler2D t0;
in vec2 uv;
out vec4 rgba;
"""
        private const val MAX_X = HEADER + """
void main(){
    ivec2 p=ivec2(gl_FragCoord.xy);
    float m=0.;
    for(int x=-2;x<=2;x++){
        ivec2 q=clamp(p+ivec2(x,0),ivec2(0),textureSize(t0,0)-1);
        m=max(m,dot(texelFetch(t0,q,0).rgb,vec3(.299,.587,.114)));
    }
    rgba=vec4(m,0.,0.,1.);
}"""
        private const val MAX_Y = HEADER + """
void main(){
    ivec2 p=ivec2(gl_FragCoord.xy);
    float m=0.;
    for(int y=-2;y<=2;y++){
        ivec2 q=clamp(p+ivec2(0,y),ivec2(0),textureSize(t0,0)-1);
        m=max(m,texelFetch(t0,q,0).x);
    }
    rgba=vec4(m,0.,0.,1.);
}"""
        private const val CLAMP = HEADER + """
uniform sampler2D t1;
void main(){
    ivec2 p=ivec2(gl_FragCoord.xy);
    vec3 c=texelFetch(t0,p,0).rgb;
    float diff=max(0.,dot(c,vec3(.299,.587,.114))-texelFetch(t1,p,0).x);
    rgba=vec4(c-vec3(diff),1.);
}"""
        private const val RESIZE = HEADER + "void main(){rgba=texture(t0,uv);}"
        private const val OVERLAY = HEADER + """
uniform sampler2D t1;
void main(){
    ivec2 p=ivec2(gl_FragCoord.xy);
    rgba=vec4(clamp(texelFetch(t0,p,0).rgb+texelFetch(t1,p,0).rgb,0.,1.),1.);
}"""
        private const val SHUFFLE = """
uniform sampler2D t1;
void main(){
    ivec2 p=ivec2(gl_FragCoord.xy);
    int c=(p.y&1)*2+(p.x&1);
    ivec2 q=p/2;
    float r=texelFetch(t1,q,0)[c];
"""
        private const val SHUFFLE_RGB = HEADER + """
uniform sampler2D t2;
uniform sampler2D t3;
""" + SHUFFLE + """
    vec3 rgb=vec3(r,texelFetch(t2,q,0)[c],texelFetch(t3,q,0)[c]);
    rgba=vec4(clamp(texture(t0,uv).rgb+rgb,0.,1.),1.);
}"""
        private const val SHUFFLE_Y = HEADER + SHUFFLE + """
    rgba=vec4(clamp(texture(t0,uv).rgb+vec3(r),0.,1.),1.);
}"""
    }
}
