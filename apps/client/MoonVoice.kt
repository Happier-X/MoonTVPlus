package dev.mygo

import android.annotation.SuppressLint
import android.media.*
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.ArrayBlockingQueue
import kotlin.concurrent.thread

// Same signed little-endian 16 kHz mono PCM as useVoiceChat.ts.
internal class MoonVoice(private val room: MoonRoom) {
    private val queue = ArrayBlockingQueue<ByteArray>(5)
    @Volatile private var output: AudioTrack? = null
    @Volatile private var input: AudioRecord? = null

    fun play(data: JSONObject) {
        val pcm = data.optJSONArray("audioData") ?: return
        if (data.optInt("sampleRate") != 16000 || pcm.length() !in 2..16384 || pcm.length() % 2 != 0) return
        if (output == null) {
            val size = AudioTrack.getMinBufferSize(16000, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT)
            val track = AudioTrack.Builder()
                .setAudioAttributes(AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION).build())
                .setAudioFormat(AudioFormat.Builder().setSampleRate(16000).setChannelMask(AudioFormat.CHANNEL_OUT_MONO)
                    .setEncoding(AudioFormat.ENCODING_PCM_16BIT).build()).setBufferSizeInBytes(maxOf(size, 6400)).build()
            track.play()
            output = track
            thread(name = "RoomSpeaker") {
                try {
                    while (output === track) {
                        val bytes = queue.poll(200, java.util.concurrent.TimeUnit.MILLISECONDS) ?: continue
                        if (output === track) track.write(bytes, 0, bytes.size)
                    }
                } finally {
                    track.release()
                }
            }
        }
        queue.offer(ByteArray(pcm.length()) { pcm.optInt(it).toByte() })
    }

    @SuppressLint("MissingPermission")
    fun start() {
        if (input != null) return
        val size = AudioRecord.getMinBufferSize(16000, AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT)
        val recorder = AudioRecord(MediaRecorder.AudioSource.VOICE_COMMUNICATION, 16000,
            AudioFormat.CHANNEL_IN_MONO, AudioFormat.ENCODING_PCM_16BIT, maxOf(size, 12800))
        try {
            recorder.startRecording()
            check(recorder.recordingState == AudioRecord.RECORDSTATE_RECORDING)
        } catch (e: Exception) {
            recorder.release()
            throw e
        }
        input = recorder
        thread(name = "RoomMicrophone") {
            try {
                val samples = ShortArray(1600)
                while (input === recorder) {
                    val count = recorder.read(samples, 0, samples.size)
                    if (count <= 0) break
                    var energy = 0L
                    for (i in 0 until count) energy += samples[i].toLong() * samples[i]
                    if (energy < count * 107374L) continue
                    val bytes = JSONArray()
                    for (i in 0 until count) {
                        val v = samples[i].toInt()
                        bytes.put(v and 255).put((v shr 8) and 255)
                    }
                    if (input === recorder) room.send("voice:audio-chunk", JSONObject().put("sampleRate", 16000).put("audioData", bytes))
                }
            } finally {
                recorder.release()
                room.main.post {
                    if (input === recorder) {
                        input = null
                        room.stopMic()
                        room.error("语音采集已中断")
                    }
                }
            }
        }
    }

    fun stop() {
        val recorder = input
        input = null
        runCatching { recorder?.stop() }
    }

    fun close() {
        stop()
        output = null
        queue.clear()
    }
}
