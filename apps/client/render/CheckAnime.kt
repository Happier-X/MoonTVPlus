package dev.mygo

import java.io.File

/** Export the exact native pass graph for the desktop GLES test. No Android SDK required. */
fun main(args: Array<String>) {
    val directory = File(args.single()).apply { mkdirs() }
    val kernels = mutableMapOf<String, Int>()
    for (name in MoonAnime.MODES + listOf("S", "M")) {
        val compact = name == "S" || name == "M"
        for (scale in if (compact) setOf(4) else MoonAnime.SCALES) {
            val p = MoonAnime(97, 55, name, scale)
            check(!p.fits(64, 16, Long.MAX_VALUE))
            check(!p.fits(4096, 16, p.bytes-1))
            check(p.fits(4096, 16, p.bytes))
            if (!compact) check(!p.fits(4096, 13, p.bytes))
            check(p.textures[p.last].w in p.output.w..p.output.w+1)
            check(p.textures[p.last].h in p.output.h..p.output.h+1)
            File(directory, "$name-$scale.graph").printWriter().use { out ->
                out.println("$name $scale " + p.last + " " + p.output.w + " " + p.output.h)
                out.println(p.textures.joinToString(" ") { "${it.w},${it.h}" })
                for (pass in p.passes) {
                    val index = kernels.getOrPut(pass.shader) {
                        File(directory, "kernel${kernels.size}.glsl").writeText(pass.shader)
                        kernels.size
                    }
                    check(pass.target !in pass.inputs)
                    pass.weights()?.let { check(it.size % 16 == 4 && it.all { f -> f.isFinite() }) }
                    out.println(listOf(pass.label, index, pass.target, pass.inputs.joinToString(","),
                        pass.encoded ?: "-").joinToString(" "))
                }
            }
        }
    }
    check(runCatching { MoonAnime(640,360,"B",5) }.isFailure)
    check(runCatching { MoonAnime(640,360,"BAD",4) }.isFailure)
    check(runCatching { MoonAnime(640,360,"S",6) }.isFailure)
    check(!MoonAnime(1280,720,"AA",8).fits(4096,16,160L shl 20))
    println("26 graphs, ${kernels.size} kernels. 360p 2x estimated MiB: " +
        MoonAnime.MODES.joinToString { "$it=" + MoonAnime(640,360,it,4).bytes/(1 shl 20) })
}
