package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func testRoomMedia(owner bool, send func(string)) *roomMedia {
	return &roomMedia{id: "v1", owner: owner, sid: "self", room: viewingRoom{ID: "r", RoomType: "screen", OwnerName: "owner"},
		members:  ui.NewSignalFunc([]roomMember{{ID: "owner", IsOwner: true}, {ID: "member"}}, nil),
		commands: make(chan roomCommand, 20), send: send, status: ui.NewSignal(""), mic: ui.NewSignal(false), micBusy: ui.NewSignal(false),
		watching: ui.NewSignal(false), screenBusy: ui.NewSignal(false), sharing: ui.NewSignal(false), relay: ui.NewSignal(false), listening: ui.NewSignal(false)}
}
func TestRoomMediaAuthorization(t *testing.T) {
	var frames []string
	m := testRoomMedia(false, func(v string) { frames = append(frames, v) })
	packet := func(user string) json.RawMessage { b, _ := json.Marshal(map[string]string{"userId": user}); return b }
	m.receive("screen:start", nil)
	m.receive("screen:offer", packet("owner"))
	if !m.sharing.Peek() || len(m.commands) != 0 {
		t.Fatal("must wait for manual consent")
	}
	m.watching.Set(true)
	for _, user := range []string{"member", "stranger", "self"} {
		m.receive("screen:offer", packet(user))
		m.receive("screen:ice", packet(user))
	}
	if len(m.commands) > 0 {
		t.Fatal("non-owner attempted to share")
	}
	m.receive("screen:offer", packet("owner"))
	if len(m.commands) != 1 || (<-m.commands)["event"] != "screen:offer" {
		t.Fatal("owner signal missing")
	}
	m.receive("screen:stop", nil)
	if m.watching.Peek() || m.sharing.Peek() || len(m.commands) != 1 || (<-m.commands)["op"] != "stopScreen" {
		t.Fatal("screen did not stop")
	}
	m.receive("voice:offer", packet("member"))
	m.receive("voice:audio-chunk", packet("member"))
	if len(m.pending) != 1 || len(m.commands) > 0 {
		t.Fatal("unexpected media before voice consent")
	}
	m.relay.Set(true)
	m.listening.Set(true)
	m.receive("voice:offer", packet("member"))
	m.receive("voice:audio-chunk", packet("stranger"))
	m.receive("voice:audio-chunk", packet("member"))
	if len(m.commands) != 1 || (<-m.commands)["event"] != "voice:audio-chunk" {
		t.Fatal("relay boundary")
	}
	m.nativeEvent([]byte(`{"session":"old","event":"micOn"}`))
	if m.mic.Peek() {
		t.Fatal("stale session")
	}
	chunk := []byte(`{"session":"v1","event":"voice:audio-chunk","data":{"audioData":[1,2],"sampleRate":16000}}`)
	m.nativeEvent(chunk)
	if len(frames) != 0 {
		t.Fatal("sent while muted")
	}
	m.nativeEvent([]byte(`{"session":"v1","event":"micOn"}`))
	m.nativeEvent(chunk)
	if len(frames) != 1 || !strings.Contains(frames[0], `"roomId":"r"`) {
		t.Fatal(frames)
	}
}
func TestRoomCaptureStopUnderLoad(t *testing.T) {
	m := testRoomMedia(true, func(string) {})
	m.listening.Set(true)
	for range 200 {
		m.receive("voice:audio-chunk", json.RawMessage(`{"userId":"member"}`))
	}
	m.call("stopMic", nil)
	m.call("stopScreen", nil)
	var stops []string
	for len(m.commands) > 0 {
		if op := (<-m.commands)["op"].(string); op != "signal" {
			stops = append(stops, op)
		}
	}
	if strings.Join(stops, ",") != "stopMic,stopScreen" {
		t.Fatal(stops)
	}
}
func TestProjectionStartsOnlyAfterGrant(t *testing.T) {
	var frames []string
	m := testRoomMedia(true, func(v string) { frames = append(frames, v) })
	m.receive("screen:start", nil)
	m.nativeEvent([]byte(`{"session":"v1","event":"screenOff"}`))
	if len(frames) != 0 || m.sharing.Peek() {
		t.Fatal("remote packet started projection")
	}
	m.nativeEvent([]byte(`{"session":"v1","event":"screenOn"}`))
	m.receive("screen:viewer-ready", json.RawMessage(`{"userId":"member"}`))
	m.nativeEvent([]byte(`{"session":"v1","event":"screenOff"}`))
	if len(frames) != 2 || !strings.Contains(frames[0], "screen:start") || !strings.Contains(frames[1], "screen:stop") || len(m.commands) != 1 || m.sharing.Peek() {
		t.Fatal(frames)
	}
}
