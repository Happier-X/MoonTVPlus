package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

type roomVideo struct {
	Type    string  `json:"type"`
	Source  string  `json:"source"`
	ID      string  `json:"videoId"`
	Name    string  `json:"videoName"`
	Year    string  `json:"videoYear"`
	Episode int     `json:"episode"`
	Time    float64 `json:"currentTime"`
	Playing bool    `json:"isPlaying"`
	Rate    float64 `json:"playbackRate"`
}
type viewingRoom struct {
	ID, Name, OwnerName, RoomType string
	MemberCount                   int
	CurrentState                  roomVideo
}
type roomReply struct {
	Success bool
	Error   string
	Room    viewingRoom
}
type roomMessage struct{ UserName, Content string }

func roomFrame(event, ack string, args ...any) string {
	data, _ := json.Marshal(append([]any{event}, args...))
	return "42" + ack + string(data)
}

// Default namespace only. Acknowledgements are limited to list, create and join.
func roomPacket(frame string) (string, json.RawMessage) {
	start := strings.IndexByte(frame, '[')
	if start < 2 {
		return "", nil
	}
	var args []json.RawMessage
	if json.Unmarshal([]byte(frame[start:]), &args) != nil || len(args) == 0 {
		return "", nil
	}
	switch frame[:start] {
	case "431":
		return "list", args[0]
	case "432":
		return "create", args[0]
	case "433":
		return "join", args[0]
	case "42":
		var event string
		if json.Unmarshal(args[0], &event) != nil {
			return "", nil
		}
		if len(args) > 1 {
			return event, args[1]
		}
		return event, nil
	}
	return "", nil
}

func (c *apiClient) roomConnection(ctx context.Context, cfg androidHomeConfig) (*websocket.Conn, string, error) {
	external := cfg.WatchRoom.ServerType == "external"
	base := c.base
	if external {
		base = cfg.WatchRoom.ExternalServerURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.Scheme != "https" && u.Scheme != "wss" {
		return nil, "", errors.New("观影室需要安全的服务器地址")
	}
	u.Scheme = "wss"
	u.Path = "/socket.io/"
	u.RawQuery = "EIO=4&transport=websocket"
	u.Fragment = ""
	conf, err := websocket.NewConfig(u.String(), c.base)
	if err != nil {
		return nil, "", err
	}
	handshake := "40"
	if external {
		auth, err := requestJSON[struct{ ExternalServerAuth, ExternalAppID string }](ctx, c, "/api/watch-room-auth")
		if err != nil {
			return nil, "", err
		}
		fields := map[string]string{}
		if auth.ExternalServerAuth != "" {
			fields["token"] = auth.ExternalServerAuth
			conf.Header.Set("Authorization", "Bearer "+auth.ExternalServerAuth)
		}
		if auth.ExternalAppID != "" {
			fields["appId"] = auth.ExternalAppID
		}
		b, _ := json.Marshal(fields)
		handshake += string(b)
	} else {
		conf.Header.Set("Cookie", "auth="+c.currentToken())
	}
	dial, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	conn, err := conf.DialContext(dial)
	return conn, handshake, err
}

func (c *apiClient) runRoom(parent context.Context, cfg androidHomeConfig, out <-chan string, receive func(string)) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	conn, hello, err := c.roomConnection(ctx, cfg)
	if err != nil {
		return
	}
	conn.MaxPayloadBytes = 1 << 20
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	send := func(msg string) bool {
		conn.SetWriteDeadline(time.Now().Add(6 * time.Second))
		return websocket.Message.Send(conn, msg) == nil
	}
	ready := false
	for {
		var frame string
		conn.SetReadDeadline(time.Now().Add(55 * time.Second))
		if err := websocket.Message.Receive(conn, &frame); err != nil || ctx.Err() != nil {
			return
		}
		switch {
		case strings.HasPrefix(frame, "0{"):
			if !send(hello) {
				return
			}
		case frame == "2":
			if !send("3") {
				return
			}
		case strings.HasPrefix(frame, "40") && !ready:
			ready = true
			go func() {
				tick := time.NewTicker(12 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case msg := <-out:
						if !send(msg) {
							cancel()
							return
						}
					case <-tick.C:
						if !send(roomFrame("heartbeat", "")) {
							cancel()
							return
						}
					}
				}
			}()
			receive("ready")
		case strings.HasPrefix(frame, "44"), frame == "41", frame == "1":
			return
		case ready:
			receive(frame)
		}
	}
}
