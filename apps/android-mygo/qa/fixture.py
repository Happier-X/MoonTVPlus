"""Loopback-only MoonTVPlus acceptance fixture. Run with Python 3 and FFmpeg."""

import argparse
import hmac
import json
import ssl
import subprocess
import tempfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

TITLE = "MyGo 验收影片"
SESSION = "fixture-session"
EXPIRED = "fixture-expired"
FIXTURE_PASSWORD = "fixture-only"


def generate_media(directory):
    subprocess.run([
        "ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
        "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24",
        "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100",
        "-t", "40", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
        "-g", "48", "-c:a", "aac", "-movflags", "+faststart", str(directory / "sample.mp4"),
    ], check=True)
    subprocess.run([
        "ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
        "-i", str(directory / "sample.mp4"), "-c", "copy",
        "-hls_time", "2", "-hls_playlist_type", "vod", str(directory / "variant.m3u8"),
    ], check=True)
    (directory / "master.m3u8").write_text(
        "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=400000,RESOLUTION=320x180\nvariant.m3u8\n",
        encoding="ascii",
    )


def make_handler(directory, reject_media_once, fixture_password=FIXTURE_PASSWORD):
    records, favorites, history = {}, {}, []
    auth = {"mediaRejected": False, "mediaRefreshed": False}

    class FixtureHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_GET(self):
            self.dispatch()

        def do_POST(self):
            self.dispatch()

        def do_DELETE(self):
            self.dispatch()

        def do_PATCH(self):
            self.dispatch()

        def send_body(self, data, status=200, content_type="application/json; charset=utf-8"):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            try:
                self.wfile.write(data)
            except (BrokenPipeError, ConnectionResetError):
                pass

        def reply(self, value, status=200):
            self.send_body(json.dumps(value, ensure_ascii=False).encode(), status)

        def dispatch(self):
            path = urlsplit(self.path).path
            params = parse_qs(urlsplit(self.path).query)
            length = int(self.headers.get("Content-Length", 0))
            body = json.loads(self.rfile.read(length)) if length else {}
            bearer = self.headers.get("Authorization")
            cookie = self.headers.get("Cookie")

            if path == "/api/login" and self.command == "POST":
                if not hmac.compare_digest(str(body.get("password", "")), fixture_password):
                    self.reply({"error": "验收账号密码错误"}, 401)
                    return
                auth.update(mediaRejected=False, mediaRefreshed=False)
                self.reply({"ok": True, "token": EXPIRED, "auth": {"username": "fixture", "role": "user"}})
                return
            if path == "/api/auth/refresh" and self.command == "POST":
                if bearer not in ("Bearer " + EXPIRED, "Bearer " + SESSION) or cookie != "auth=" + bearer[7:]:
                    self.reply({"error": "验收会话无效"}, 401)
                    return
                if auth["mediaRejected"]:
                    auth["mediaRefreshed"] = True
                self.reply({"ok": True, "token": SESSION})
                return
            if path == "/downloads/latest.json":
                self.reply({"version": "1.9.42", "versionCode": 52, "apk": {"name": "moontvplus-phone-latest.apk"}})
                return
            if path.startswith("/media/") or path.startswith("/api/proxy/vod/"):
                protected = not path.startswith("/media/")
                if protected and (bearer != "Bearer " + SESSION or cookie != "auth=" + SESSION):
                    self.reply({"error": "媒体请求需要站点会话"}, 401)
                    return
                if (protected and reject_media_once and not auth["mediaRefreshed"]
                        and Path(path).suffix == ".ts"):
                    auth["mediaRejected"] = True
                    self.reply({"error": "分片验收 401，刷新后重试"}, 401)
                    return
                name = "master.m3u8" if path == "/api/proxy/vod/m3u8" else Path(path).name
                if name not in {"master.m3u8", "variant.m3u8", "sample.mp4"} and not (
                        name.startswith("variant") and name.endswith(".ts") and name[7:-3].isdigit()):
                    self.reply({"error": "unknown media"}, 404)
                    return
                file = directory / name
                if not file.is_file():
                    self.reply({"error": "missing media"}, 404)
                    return
                kinds = {".mp4": "video/mp4", ".m3u8": "application/vnd.apple.mpegurl", ".ts": "video/mp2t"}
                self.send_body(file.read_bytes(), content_type=kinds[file.suffix])
                return
            if bearer != "Bearer " + SESSION or cookie != "auth=" + SESSION:
                self.reply({"error": "请刷新验收会话"}, 401)
                return

            origin = ("https" if isinstance(self.connection, ssl.SSLSocket) else "http") + "://" + self.headers["Host"]
            def item(source):
                return {
                    "id": "1", "title": TITLE, "year": "2026", "source": source,
                    "source_name": {"direct": "直连", "protected": "鉴权 HLS"}[source],
                    "desc": "本机生成的测试图与测试音", "douban_id": 1,
                    "episodes": [
                        origin + "/media/sample.mp4",
                        origin + "/media/master.m3u8" if source == "direct" else "/api/proxy/vod/m3u8",
                    ],
                    "episodes_titles": ["MP4", "HLS"],
                }

            if path in ("/api/detail", "/api/source-detail"):
                self.reply(item(params.get("source", ["direct"])[0]))
            elif path == "/api/search":
                self.reply({"results": [item("direct"), item("protected")]})
            elif path == "/api/search/ws":
                events = [{"type": "start"}] + [
                    {"type": "source_result", "results": [item(source)]}
                    for source in ("direct", "protected")
                ] + [{"type": "complete"}]
                self.send_body("".join("data: " + json.dumps(event) + "\n\n" for event in events).encode(),
                               content_type="text/event-stream")
            elif path == "/api/server-config":
                self.reply({"Announcement": "MyGo 回环验收站", "EnableComments": True, "CanWatchLive": False})
            elif path == "/api/douban/categories":
                self.reply({"list": [{"title": TITLE, "year": "2026", "rate": "9.0"}]})
            elif path == "/api/douban-comments":
                self.reply({"comments": [{"author": "夹具", "content": "验收短评"}]})
            elif path == "/api/douban-recommendations":
                self.reply({"recommendations": [{"title": TITLE}]})
            elif path == "/api/tmdb/search":
                self.reply({"results": [{"id": 1, "media_type": "movie", "title": TITLE, "release_date": "2026-01-01"}]})
            elif path == "/api/tmdb/detail":
                self.reply({"overview": "验收简介", "release_date": "2026-01-01", "runtime": 1, "vote_average": 8.5})
            elif path == "/api/search/suggestions":
                self.reply({"suggestions": [{"text": TITLE}]})
            elif path == "/api/searchhistory":
                if self.command == "POST":
                    history.insert(0, body["keyword"])
                self.reply(history)
            elif path in ("/api/playrecords", "/api/favorites"):
                table, field = (records, "record") if path.endswith("/playrecords") else (favorites, "favorite")
                key = params.get("key", [""])[0]
                if self.command == "POST":
                    table[body["key"]] = body[field]
                    self.reply({"success": True})
                elif self.command == "DELETE":
                    if key:
                        table.pop(key, None)
                    else:
                        table.clear()
                    self.reply({"success": True})
                else:
                    self.reply(table.get(key) if key else table.copy())
            elif path == "/api/local-settings-sync":
                self.reply({"enabled": False, "mode": "off"})
            else:
                self.reply({"error": "夹具未实现此站点接口"}, 404)

    return FixtureHandler


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=18787)
    parser.add_argument("--media-401", action="store_true", help="reject protected segments until session refresh")
    parser.add_argument("--empty-password", action="store_true", help="allow blank password in this loopback fixture")
    parser.add_argument("--cert", help="optional TLS certificate already trusted by the emulator")
    parser.add_argument("--key")
    args = parser.parse_args()
    if bool(args.cert) != bool(args.key):
        parser.error("--cert and --key must be specified together")
    with tempfile.TemporaryDirectory(prefix="mygo-fixture-") as folder:
        directory = Path(folder)
        generate_media(directory)
        password = "" if args.empty_password else FIXTURE_PASSWORD
        handler = make_handler(directory, args.media_401, password)
        with ThreadingHTTPServer(("127.0.0.1", args.port), handler) as server:
            scheme = "http"
            if args.cert:
                context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
                context.load_cert_chain(args.cert, args.key)
                server.socket = context.wrap_socket(server.socket, server_side=True)
                scheme = "https"
            print(f"Fixture ready: {scheme}://127.0.0.1:{args.port}", flush=True)
            try:
                server.serve_forever()
            except KeyboardInterrupt:
                pass


if __name__ == "__main__":
    main()
