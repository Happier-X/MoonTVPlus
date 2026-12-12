package dev.mygo

import org.json.JSONObject
import org.webrtc.*

// One connection per participant and media kind. No media can be acquired
// from a signaling packet. Local tracks come from the permission flow.
internal class MoonPeer(
    private val room: MoonRoom, val kind: String, val user: String
) : PeerConnection.Observer {
    private val pending = mutableListOf<IceCandidate>()
    private var remote = false
    private var closed = false
    private var outgoing: MediaStreamTrack? = null
    private var sender: RtpSender? = null
    private val pc: PeerConnection

    init {
        val servers = listOf("stun:stun.cloudflare.com:3478", "stun:stun.l.google.com:19302",
            "stun:stun1.l.google.com:19302").map { PeerConnection.IceServer.builder(it).createIceServer() }
        val config = PeerConnection.RTCConfiguration(servers)
        config.sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
        pc = checkNotNull(room.factory.createPeerConnection(config, this))
    }

    private fun post(fn: () -> Unit) {
        room.main.post {
            if (!closed) runCatching(fn).onFailure { room.error("媒体协商失败，请重试") }
        }
    }

    private fun signal(action: String, value: JSONObject) {
        room.send("$kind:$action", JSONObject().put("targetUserId", user)
            .put(if (action == "ice") "candidate" else action, value))
    }

    private inner class Sdp(val after: () -> Unit = {}) : SdpObserver {
        override fun onCreateSuccess(s: SessionDescription) = post {
            pc.setLocalDescription(Sdp {
                val type = s.type.canonicalForm()
                signal(type, JSONObject().put("type", type).put("sdp", s.description))
            }, s)
        }
        override fun onSetSuccess() = post(after)
        override fun onCreateFailure(message: String) = post { room.error("无法创建媒体连接") }
        override fun onSetFailure(message: String) = post { room.error("对端媒体参数不兼容") }
    }

    private fun attach() {
        val track = if (kind == "screen") room.video else room.audio
        if (track != null && outgoing !== track) {
            sender = pc.addTrack(track, listOf("moon"))
            if (kind == "voice") pc.setAudioRecording(true)
            outgoing = track
        }
    }

    // Keep the receive side of this peer alive when the local mic stops.
    fun detachMic() {
        if (closed || kind != "voice" || outgoing == null) return
        pc.setAudioRecording(false)
        sender?.let { check(pc.removeTrack(it)) }
        sender = null
        outgoing = null
    }

    fun offer() {
        if (closed || pc.signalingState() != PeerConnection.SignalingState.STABLE) return
        attach()
        pc.createOffer(Sdp(), MediaConstraints())
    }

    fun receive(action: String, data: JSONObject) {
        if (action == "ice") {
            val ice = data.getJSONObject("candidate")
            val c = IceCandidate(ice.optString("sdpMid"), ice.optInt("sdpMLineIndex"), ice.getString("candidate"))
            if (remote) pc.addIceCandidate(c) else if (pending.size < 64) pending.add(c)
            return
        }
        val packet = data.getJSONObject(action)
        val type = if (action == "offer") SessionDescription.Type.OFFER else SessionDescription.Type.ANSWER
        if (packet.getString("type") != action) return
        pc.setRemoteDescription(Sdp {
            remote = true
            pending.forEach { pc.addIceCandidate(it) }
            pending.clear()
            if (action == "offer") {
                attach()
                pc.createAnswer(Sdp(), MediaConstraints())
            }
        }, SessionDescription(type, packet.getString("sdp")))
    }

    fun close() {
        if (closed) return
        closed = true
        pc.dispose()
    }

    override fun onIceCandidate(c: IceCandidate) = post {
        signal("ice", JSONObject().put("sdpMid", c.sdpMid).put("sdpMLineIndex", c.sdpMLineIndex).put("candidate", c.sdp))
    }
    override fun onTrack(t: RtpTransceiver) {
        val track = t.receiver.track()
        if (kind == "screen" && track is VideoTrack) post { room.display(track) }
    }
    override fun onIceConnectionChange(state: PeerConnection.IceConnectionState) = post {
        if (state == PeerConnection.IceConnectionState.FAILED) {
            room.error(if (kind == "screen") "屏幕连接失败，请重新接收" else "语音直连失败，请尝试中转")
        }
    }
    override fun onSignalingChange(state: PeerConnection.SignalingState) {}
    override fun onIceConnectionReceivingChange(receiving: Boolean) {}
    override fun onIceGatheringChange(state: PeerConnection.IceGatheringState) {}
    override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>) {}
    override fun onAddStream(stream: MediaStream) {}
    override fun onRemoveStream(stream: MediaStream) {}
    override fun onDataChannel(channel: DataChannel) {}
    override fun onRenegotiationNeeded() {}
}
