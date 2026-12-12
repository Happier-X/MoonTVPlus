package dev.mygo

import android.graphics.SurfaceTexture
import android.opengl.EGL14 as E
import android.opengl.EGLConfig
import android.opengl.GLES11Ext.GL_TEXTURE_EXTERNAL_OES
import android.opengl.GLES30 as G
import android.view.Surface

/** One GL thread and one private context per active upscaler. */
internal class MoonGpu(private val plan: MoonAnime) {
    private val w = plan.textures.first().w
    private val h = plan.textures.first().h
    private val display = E.eglGetDisplay(E.EGL_DEFAULT_DISPLAY)
    private var context = E.EGL_NO_CONTEXT
    private var window = E.EGL_NO_SURFACE
    private var scratch = E.EGL_NO_SURFACE
    private lateinit var config: EGLConfig
    private val tex = IntArray(plan.textures.size)
    private val fbo = IntArray(1)
    private val transform = FloatArray(16)
    private val dims = IntArray(2)
    private var camera = 0
    private var blit = 0
    private class Stage(val pass: MoonAnime.Pass, val id: Int) {
        val data = pass.weights()
        val weights = if (data == null) -1 else G.glGetUniformLocation(id, "weights[0]")
        val bias = if (data == null) -1 else G.glGetUniformLocation(id, "bias")
        init { check(data == null || weights >= 0 && bias >= 0) }
    }
    private var stages = emptyList<Stage>()
    private var input: SurfaceTexture? = null
    private var output: Surface? = null
    private var source: Surface? = null

    private fun program(fragment: String): Int {
        val p = G.glCreateProgram()
        fun add(type: Int, code: String) {
            val shader = G.glCreateShader(type)
            G.glShaderSource(shader, code)
            G.glCompileShader(shader)
            G.glGetShaderiv(shader, G.GL_COMPILE_STATUS, dims, 0)
            check(dims[0] != 0) { "shader compilation" }
            G.glAttachShader(p, shader)
            G.glDeleteShader(shader)
        }
        add(G.GL_VERTEX_SHADER, VERTEX)
        add(G.GL_FRAGMENT_SHADER, fragment)
        G.glLinkProgram(p)
        G.glGetProgramiv(p, G.GL_LINK_STATUS, dims, 0)
        check(dims[0] != 0) { "shader link" }
        G.glUseProgram(p)
        for (i in 0..13) {
            val loc = G.glGetUniformLocation(p, "t" + i)
            if (loc >= 0) G.glUniform1i(loc, i)
        }
        return p
    }

    private fun target(index: Int, width: Int, height: Int) {
        G.glBindFramebuffer(G.GL_FRAMEBUFFER, fbo[0])
        G.glFramebufferTexture2D(G.GL_FRAMEBUFFER, G.GL_COLOR_ATTACHMENT0, G.GL_TEXTURE_2D, tex[index], 0)
        G.glViewport(0, 0, width, height)
    }

    // Prepare every pass and validate the signed FP16 render targets before
    // redirecting the decoder. Five kernels serve all seven preset models.
    fun prepare(budget: Long, cancelled: () -> Boolean, onFrame: () -> Unit): Surface {
        check(E.eglInitialize(display, null, 0, null, 0))
        val attrs = intArrayOf(E.EGL_SURFACE_TYPE, E.EGL_WINDOW_BIT or E.EGL_PBUFFER_BIT,
            E.EGL_RENDERABLE_TYPE, 0x40, E.EGL_RED_SIZE, 8, E.EGL_GREEN_SIZE, 8,
            E.EGL_BLUE_SIZE, 8, E.EGL_ALPHA_SIZE, 8, E.EGL_NONE)
        val configs = arrayOfNulls<EGLConfig>(1)
        check(E.eglChooseConfig(display, attrs, 0, configs, 0, 1, dims, 0))
        config = checkNotNull(configs[0])
        context = E.eglCreateContext(display, config, E.EGL_NO_CONTEXT,
            intArrayOf(E.EGL_CONTEXT_CLIENT_VERSION, 3, E.EGL_NONE), 0)
        check(context != E.EGL_NO_CONTEXT)
        scratch = E.eglCreatePbufferSurface(display, config,
            intArrayOf(E.EGL_WIDTH, 1, E.EGL_HEIGHT, 1, E.EGL_NONE), 0)
        check(scratch != E.EGL_NO_SURFACE && E.eglMakeCurrent(display, scratch, scratch, context))
        check(G.glGetString(G.GL_EXTENSIONS).contains("GL_OES_EGL_image_external_essl3"))
        fun limit(name: Int): Int {
            G.glGetIntegerv(name, dims, 0)
            return dims[0]
        }
        check(plan.fits(limit(G.GL_MAX_TEXTURE_SIZE), limit(G.GL_MAX_TEXTURE_IMAGE_UNITS), budget))
        camera = program(CAMERA)
        blit = program(BLIT)
        val programs = mutableMapOf<String, Int>()
        stages = plan.passes.map { pass ->
            check(!cancelled())
            Stage(pass, programs.getOrPut(pass.shader) { program(pass.shader) })
        }
        G.glGenTextures(tex.size, tex, 0)
        G.glGenFramebuffers(1, fbo, 0)
        for ((i, size) in plan.textures.withIndex()) {
            check(!cancelled())
            G.glBindTexture(G.GL_TEXTURE_2D, tex[i])
            val format = if (i == 0 || plan.light && i == plan.last) G.GL_RGBA8 else G.GL_RGBA16F
            G.glTexStorage2D(G.GL_TEXTURE_2D, 1, format, size.w, size.h)
            sampling(G.GL_TEXTURE_2D, G.GL_LINEAR)
            target(i, size.w, size.h)
            check(G.glGetError() == G.GL_NO_ERROR &&
                G.glCheckFramebufferStatus(G.GL_FRAMEBUFFER) == G.GL_FRAMEBUFFER_COMPLETE)
        }
        G.glGenTextures(1, dims, 0)
        G.glBindTexture(GL_TEXTURE_EXTERNAL_OES, dims[0])
        sampling(GL_TEXTURE_EXTERNAL_OES, G.GL_LINEAR)
        check(G.glGetError() == G.GL_NO_ERROR)
        val st = SurfaceTexture(dims[0])
        input = st
        st.setDefaultBufferSize(w, h)
        st.setOnFrameAvailableListener({ onFrame() }, android.os.Handler(android.os.Looper.myLooper()!!))
        return Surface(st).also { source = it }
    }

    private fun sampling(kind: Int, filter: Int) {
        G.glTexParameteri(kind, G.GL_TEXTURE_MIN_FILTER, filter)
        G.glTexParameteri(kind, G.GL_TEXTURE_MAG_FILTER, filter)
        G.glTexParameteri(kind, G.GL_TEXTURE_WRAP_S, G.GL_CLAMP_TO_EDGE)
        G.glTexParameteri(kind, G.GL_TEXTURE_WRAP_T, G.GL_CLAMP_TO_EDGE)
    }

    fun connect(t: SurfaceTexture) {
        // A direct decoder can leave its input dimensions on this texture.
        t.setDefaultBufferSize(plan.output.w, plan.output.h)
        val out = Surface(t)
        output = out
        window = E.eglCreateWindowSurface(display, config, out, intArrayOf(E.EGL_NONE), 0)
        check(window != E.EGL_NO_SURFACE && E.eglMakeCurrent(display, window, window, context))
    }

    private fun bind(unit: Int, index: Int) {
        G.glActiveTexture(G.GL_TEXTURE0 + unit)
        G.glBindTexture(G.GL_TEXTURE_2D, tex[index])
    }

    fun render() {
        val st = checkNotNull(input)
        st.updateTexImage()
        st.getTransformMatrix(transform)
        target(0, w, h)
        G.glUseProgram(camera)
        G.glUniformMatrix4fv(G.glGetUniformLocation(camera, "transform"), 1, false, transform, 0)
        G.glDrawArrays(G.GL_TRIANGLES, 0, 3)
        for (stage in stages) {
            val pass = stage.pass
            val size = plan.textures[pass.target]
            target(pass.target, size.w, size.h)
            G.glUseProgram(stage.id)
            for (unit in pass.inputs.indices) bind(unit, pass.inputs[unit])
            stage.data?.let { data ->
                G.glUniformMatrix4fv(stage.weights, (data.size-4)/16, false, data, 0)
                G.glUniform4fv(stage.bias, 1, data, data.size-4)
            }
            G.glDrawArrays(G.GL_TRIANGLES, 0, 3)
        }
        G.glBindFramebuffer(G.GL_FRAMEBUFFER, 0)
        check(E.eglQuerySurface(display, window, E.EGL_WIDTH, dims, 0))
        check(E.eglQuerySurface(display, window, E.EGL_HEIGHT, dims, 1))
        G.glViewport(0, 0, dims[0], dims[1])
        G.glUseProgram(blit)
        bind(0, plan.last)
        G.glDrawArrays(G.GL_TRIANGLES, 0, 3)
        check(G.glGetError() == G.GL_NO_ERROR && E.eglSwapBuffers(display, window))
    }

    fun close() {
        input?.setOnFrameAvailableListener(null)
        source?.release()
        input?.release()
        E.eglMakeCurrent(display, E.EGL_NO_SURFACE, E.EGL_NO_SURFACE, E.EGL_NO_CONTEXT)
        if (window != E.EGL_NO_SURFACE) E.eglDestroySurface(display, window)
        output?.release()
        if (scratch != E.EGL_NO_SURFACE) E.eglDestroySurface(display, scratch)
        if (context != E.EGL_NO_CONTEXT) E.eglDestroyContext(display, context)
        E.eglReleaseThread()
        E.eglTerminate(display)
    }

    companion object {
        private const val VERTEX = """#version 300 es
out vec2 uv;
void main() {
    uv=vec2((gl_VertexID<<1)&2,gl_VertexID&2);
    gl_Position=vec4(uv*2.0-1.0,0.0,1.0);
}"""
        // Work in top-down image coordinates to match the trained kernels.
        private const val CAMERA = """#version 300 es
#extension GL_OES_EGL_image_external_essl3 : require
precision highp float;
uniform mat4 transform;
uniform highp samplerExternalOES t0;
in vec2 uv;
out vec4 rgba;
void main(){rgba=texture(t0,(transform*vec4(uv.x,1.0-uv.y,0.,1.)).xy);}"""
        private const val BLIT = """#version 300 es
precision highp float;
uniform highp sampler2D t0;
in vec2 uv;
out vec4 rgba;
void main(){rgba=texture(t0,vec2(uv.x,1.0-uv.y));}"""
    }
}
