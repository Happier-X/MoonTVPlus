"""Run CheckAnime.kt's actual native pass graphs on a desktop GLES context."""
import argparse
import base64
import ctypes as c
import hashlib
import os
from pathlib import Path
import re

import numpy as np
from PIL import Image, ImageDraw
from verify import HERE, I, U, S, P, function, egl_context, link

MODES = ("A", "B", "C", "AA", "BB", "CA")


def expected(name, scale):
    models = {"A": ["CNNVL", "CNNx2VL"], "B": ["CNNSoftVL", "CNNx2VL"],
              "C": ["DenoiseCNNx2VL"]}[name[0]]
    if name == "AA":
        models.append("CNNM")
    if scale in (3, 6):
        models.append("downscale")
    if name in ("BB", "CA"):
        models.append("CNNSoftM" if name == "BB" else "CNNM")
    if scale >= 6:
        models.append("CNNx2M")
    return ["maxX", "maxY", "clamp"] + models


def draw(gl, graph, programs, source, vertex, blit):
    lines = graph.read_text().splitlines()
    mode, scale, last, w, h = lines[0].split()
    last, w, h, scale = map(int, (last, w, h, scale))
    assert (w, h) == (97*scale//2, 55*scale//2)
    sizes = [tuple(map(int, size.split(","))) for size in lines[1].split()]
    sizes.append((w, h))
    textures, fbo = (U * len(sizes))(), U()
    gl.glGenTextures(len(textures), textures)
    gl.glGenFramebuffers(1, c.byref(fbo))
    gl.glBindFramebuffer(0x8D40, fbo.value)
    gl.glActiveTexture(0x84C0)
    for i, tex in enumerate(textures):
        gl.glBindTexture(0x0DE1, tex)
        for attr in [0x2800, 0x2801]:
            gl.glTexParameteri(0x0DE1, attr, 0x2601)
        for attr in [0x2802, 0x2803]:
            gl.glTexParameteri(0x0DE1, attr, 0x812F)
        byte = i in (0, len(sizes)-1) or (mode in ("M", "S") and i == last)
        gl.glTexStorage2D(0x0DE1, 1, 0x8058 if byte else 0x881A, *sizes[i])
        if i == 0:
            gl.glTexSubImage2D(0x0DE1, 0, 0, 0, *sizes[i], 0x1908, 0x1401, P(source.ctypes.data))
    order = []
    for line in lines[2:] + [f"blit end {len(sizes)-1} {last} -"]:
        name, shader, dst, inputs, data = line.split()
        if shader not in programs:
            code = blit if shader == "end" else (graph.parent/f"kernel{shader}.glsl").read_text()
            programs[shader] = link(gl, vertex, code)
        program = programs[shader]
        gl.glUseProgram(program)
        dst = int(dst)
        gl.glFramebufferTexture2D(0x8D40, 0x8CE0, 0x0DE1, textures[dst], 0)
        assert gl.glCheckFramebufferStatus(0x8D40) == 0x8CD5
        gl.glViewport(0, 0, *sizes[dst])

        def uniform(key):
            loc = function(gl, "glGetUniformLocation", I, U, S)(program, key.encode())
            assert loc >= 0, (name, key)
            return loc

        for unit, index in enumerate(inputs.split(",")):
            assert int(index) != dst
            gl.glActiveTexture(0x84C0+unit)
            gl.glBindTexture(0x0DE1, textures[int(index)])
            gl.glUniform1i(uniform(f"t{unit}"), unit)
        if data != "-":
            arr = np.frombuffer(base64.b64decode(data), "<f4")
            gl.glUniformMatrix4fv(uniform("weights[0]"), (len(arr)-4)//16, 0, P(arr.ctypes.data))
            gl.glUniform4fv(uniform("bias"), 1, P(arr[-4:].ctypes.data))
        gl.glDrawArrays(4, 0, 3)
        assert gl.glGetError() == 0, name
        if "/" not in name or name.endswith("/overlay"):
            order.append(name.split("/")[0])
    if mode in MODES:
        assert order[:-1] == expected(mode, scale), order
    out = np.empty((h, w, 4), np.uint8)
    gl.glReadPixels(0, 0, w, h, 0x1908, 0x1401, P(out.ctypes.data))
    assert gl.glGetError() == 0
    gl.glDeleteTextures(len(textures), textures)
    gl.glDeleteFramebuffers(1, c.byref(fbo))
    return out[::-1, :, :3].copy()


def main(args):
    if os.name == "nt":
        dlls = os.add_dll_directory(str(args.egl.resolve()))
        egl = c.WinDLL(str(args.egl / "libEGL.dll"))
        gl = c.WinDLL(str(args.egl / "libGLESv2.dll"))
    else:
        egl, gl = c.CDLL("libEGL.so.1"), c.CDLL("libGLESv2.so.2")
    display, surface, ctx = egl_context(egl)
    programs = {}
    try:
        gpu = (HERE.parent/"MoonGpu.kt").read_text()
        vertex, blit = [re.search(name+' = """(.*?)"""', gpu, re.S)[1] for name in ("VERTEX", "BLIT")]
        fixture = Image.new("RGBA", (97, 55), "#efedcf")
        pen = ImageDraw.Draw(fixture)
        pen.polygon([(3, 42), (32, 2), (84, 38)], fill="#ba6030", outline="#19273c")
        pen.ellipse((44, 9, 90, 50), fill="#559db2", outline="#19273c", width=2)
        pen.line((1, 47, 94, 3), fill="#1e1e39", width=2)
        source = np.asarray(fixture).copy()
        args.out.mkdir(exist_ok=True, parents=True)
        for scale in (3, 4, 6, 8):
            hashes = set()
            for name in MODES + (("S", "M") if scale == 4 else ()):
                key = f"{name}-{scale}"
                frame = draw(gl, args.graphs/(key+".graph"), programs, source, vertex, blit)
                linear = np.asarray(fixture.resize(frame.shape[1::-1], Image.Resampling.BILINEAR))[:, :, :3]
                diff = np.abs(frame.astype(float)-linear)
                assert .1 < diff.mean() < 22 and diff.max() > 12, (key, diff.mean())
                digest = hashlib.sha256(frame).hexdigest()[:10]
                assert digest not in hashes
                hashes.add(digest)
                print(key, frame.shape[1::-1], digest, round(diff.mean(), 3))
                Image.fromarray(frame).save(args.out/(key+".png"))
    finally:
        for program in programs.values():
            gl.glDeleteProgram(program)
        egl.eglMakeCurrent(P(display), None, None, None)
        egl.eglDestroySurface(P(display), P(surface))
        egl.eglDestroyContext(P(display), P(ctx))
        egl.eglTerminate(P(display))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--graphs", type=Path, required=True)
    parser.add_argument("--egl", type=Path)
    parser.add_argument("--out", type=Path, required=True)
    main(parser.parse_args())
