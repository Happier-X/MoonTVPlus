"""Offline GLES pixel test and independent libass reference, no video files needed."""
import argparse
import ctypes as c
import hashlib
import math
import os
from pathlib import Path
import re
import subprocess

import numpy as np
from PIL import Image, ImageDraw

HERE = Path(__file__).resolve().parent
P, I, U, S = c.c_void_p, c.c_int, c.c_uint, c.c_char_p


def function(lib, name, returns, *args):
    f = getattr(lib, name)
    f.argtypes = args
    f.restype = returns
    return f


def ints(*values):
    return (I * len(values))(*values)


def egl_context(egl):
    display = function(egl, "eglGetDisplay", P, P)(None)
    assert function(egl, "eglInitialize", U, P, P, P)(display, None, None)
    assert function(egl, "eglBindAPI", U, U)(0x30A0)
    attrs = ints(0x3033, 1, 0x3040, 64, 0x3024, 8, 0x3023, 8, 0x3022, 8, 0x3038)
    cfg, count = P(), I()
    assert function(egl, "eglChooseConfig", U, P, P, P, I, P)(display, attrs, c.byref(cfg), 1, c.byref(count))
    assert count.value
    ctx = function(egl, "eglCreateContext", P, P, P, P, P)(display, cfg, None, ints(0x3098, 3, 0x3038))
    surface = function(egl, "eglCreatePbufferSurface", P, P, P, P)(
        display, cfg, ints(0x3057, 16, 0x3056, 16, 0x3038))
    assert ctx and surface
    assert function(egl, "eglMakeCurrent", U, P, P, P, P)(display, surface, surface, ctx)
    return display, surface, ctx


def link(gl, vertex, fragment):
    program = function(gl, "glCreateProgram", U)()
    for kind, code in [(0x8B31, vertex), (0x8B30, fragment)]:
        shader = function(gl, "glCreateShader", U, U)(kind)
        function(gl, "glShaderSource", None, U, I, P, P)(shader, 1, c.byref(S(code.encode())), None)
        gl.glCompileShader(shader)
        ok = I()
        gl.glGetShaderiv(shader, 0x8B81, c.byref(ok))
        if not ok.value:
            buf = c.create_string_buffer(4096)
            gl.glGetShaderInfoLog(shader, len(buf), None, buf)
            raise RuntimeError(buf.value.decode())
        gl.glAttachShader(program, shader)
        gl.glDeleteShader(shader)
    gl.glLinkProgram(program)
    gl.glGetProgramiv(program, 0x8B82, c.byref(ok))
    assert ok.value, "GLES shader link"
    return program


def render(gl, source, vertex, fragments):
    h, w, _ = source.shape
    textures, fbo = (U * (1 + len(fragments)))(), U()
    gl.glGenTextures(len(textures), textures)
    gl.glGenFramebuffers(1, c.byref(fbo))
    gl.glBindFramebuffer(0x8D40, fbo.value)
    gl.glActiveTexture(0x84C0)
    for index, texture in enumerate(textures):
        final = index == len(fragments)
        byte = final or index == 0
        gl.glBindTexture(0x0DE1, texture)
        for attr in [0x2800, 0x2801]:
            gl.glTexParameteri(0x0DE1, attr, 0x2601 if byte else 0x2600)
        for attr in [0x2802, 0x2803]:
            gl.glTexParameteri(0x0DE1, attr, 0x812F)
        gl.glTexStorage2D(0x0DE1, 1, 0x8058 if byte else 0x881A, w * (1 + final), h * (1 + final))
        if not index:
            gl.glTexSubImage2D(0x0DE1, 0, 0, 0, w, h, 0x1908, 0x1401, P(source.ctypes.data))
    for i, code in enumerate(fragments):
        final = i == len(fragments) - 1
        program = link(gl, vertex, code)
        gl.glUseProgram(program)
        gl.glFramebufferTexture2D(0x8D40, 0x8CE0, 0x0DE1, textures[i+1], 0)
        assert gl.glCheckFramebufferStatus(0x8D40) == 0x8CD5, "RGBA16F framebuffer unsupported"
        gl.glViewport(0, 0, w * (1 + final), h * (1 + final))
        inputs = [0, i] if final and i else range(1, 8) if i == 7 else [i]
        for unit, tex in enumerate(inputs):
            gl.glActiveTexture(0x84C0 + unit)
            gl.glBindTexture(0x0DE1, textures[tex])
            loc = function(gl, "glGetUniformLocation", I, U, S)(program, f"t{unit}".encode())
            assert loc >= 0
            gl.glUniform1i(loc, unit)
        gl.glDrawArrays(4, 0, 3)
        assert gl.glGetError() == 0, f"GLES pass {i}"
        gl.glDeleteProgram(program)
    out = np.empty((h * 2, w * 2, 4), dtype=np.uint8)
    gl.glReadPixels(0, 0, w*2, h*2, 0x1908, 0x1401, P(out.ctypes.data))
    assert gl.glGetError() == 0
    gl.glDeleteTextures(len(textures), textures)
    gl.glDeleteFramebuffers(1, c.byref(fbo))
    return out[:, :, :3].copy()


def test_cnn(out, directory):
    if os.name == "nt":
        os.add_dll_directory(str(directory.resolve()))
        egl = c.WinDLL(str(directory.resolve() / "libEGL.dll"))
        gl = c.WinDLL(str(directory.resolve() / "libGLESv2.dll"))
    else:
        egl, gl = c.CDLL("libEGL.so.1"), c.CDLL("libGLESv2.so.2")
    display, surface, ctx = egl_context(egl)
    try:
        print(function(gl, "glGetString", S, U)(0x1F01).decode())
        text = (HERE.parent / "MoonCnnShaders.kt").read_text(encoding="utf-8")
        gpu = (HERE.parent / "MoonGpu.kt").read_text(encoding="utf-8")
        vertex = re.search('VERTEX = """(.*?)"""', gpu, re.S).group(1)
        fixture = Image.new("RGBA", (384, 216), "#e3eef2")
        d = ImageDraw.Draw(fixture)
        d.polygon([(25, 189), (115, 21), (254, 144), (313, 28), (359, 193)], fill="#556ca2", outline="#102635", width=3)
        d.ellipse((119, 39, 269, 189), fill="#f4b083", outline="#291830", width=4)
        d.arc((124, 46, 255, 146), 15, 171, fill="#291830", width=4)
        for i in range(8):
            d.line((28+i*10, 8, 4+i*10, 89), fill="#22242d", width=2)
        source = np.asarray(fixture.resize((192, 108), Image.Resampling.BOX)).copy()
        base = """#version 300 es
precision highp float; in vec2 uv; uniform highp sampler2D t0;
out vec4 rgba; void main(){rgba=texture(t0,uv);}"""
        reference = np.asarray(fixture, dtype=float)[:, :, :3]
        linear = render(gl, source, vertex, [base])
        Image.fromarray(linear).save(out / "bilinear.png")
        fixture.save(out / "reference.png")
        variants = []
        for model, block in zip(("S", "M"), text.split(" = listOf(")[1:], strict=True):
            shaders = re.findall('"""(.*?)"""', block, re.S)
            assert len(shaders) == (5 if model == "S" else 9)
            frame = render(gl, source, vertex, shaders)
            assert frame.shape == reference.shape
            delta = np.abs(frame.astype(float)-linear)
            changed = np.count_nonzero(np.max(delta, axis=2))
            assert 50 < changed < frame.shape[0]*frame.shape[1]
            def psnr(image):
                return 10*math.log10(255**2/np.mean((image-reference)**2))
            assert psnr(frame) > psnr(linear), "regression on the synthetic line fixture"
            print(model, "384x216 changed", changed, "max", delta.max(),
                  "PSNR bilinear/model", round(psnr(linear), 3), round(psnr(frame), 3))
            Image.fromarray(frame).save(out / f"cnn-{model}.png")
            variants.append(frame)
        assert not np.array_equal(*variants)
    finally:
        egl.eglMakeCurrent(P(display), None, None, None)
        egl.eglDestroySurface(P(display), P(surface))
        egl.eglDestroyContext(P(display), P(ctx))
        egl.eglTerminate(P(display))


def test_ass(out):
    # Fixed media timestamps compare a moving vector's mask and fade with the
    # initial blank frame. Resample an earlier timestamp in a fresh filter.
    frames, centers, spans = [], [], []
    for ms in (0, 600, 1200, 2000, 3100, 1200):
        data = subprocess.check_output([
            "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=black:s=384x216:r=25",
            "-vf", f"setpts=PTS+{ms}/1000/TB,ass=fixture.ass", "-frames:v", "1",
            "-pix_fmt", "rgb24", "-f", "rawvideo", "-"], cwd=HERE)
        image = np.frombuffer(data, np.uint8).reshape(216, 384, 3)
        Image.fromarray(image).save(out / f"ass-{ms}.png")
        mask = image[:155].max(axis=2) > 16
        frames.append(image)
        x = np.nonzero(mask)[1]
        if len(x):
            centers.append(x.mean())
            spans.append(np.ptp(x))
        print("ASS", ms, len(x), round(x.mean(), 1) if len(x) else "-", hashlib.sha256(data).hexdigest()[:10])
    assert np.array_equal(frames[0], frames[4]) and np.array_equal(frames[2], frames[5])
    assert not frames[0].any() and len(centers) == 4
    assert centers[0] < centers[1] < centers[2] and centers[1] == centers[3]
    assert max(spans) - min(spans) > 5, "vector did not rotate"
    assert not np.array_equal(frames[1][155:], frames[2][155:]), "karaoke did not advance"
    assert frames[1][:155].max() < frames[2][:155].max()
    assert frames[2][:155].any() and not np.array_equal(frames[2][:155], frames[3][:155])


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--egl", type=Path, help="Directory with ANGLE DLLs (Windows)")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    test_cnn(args.out, args.egl)
    test_ass(args.out)
