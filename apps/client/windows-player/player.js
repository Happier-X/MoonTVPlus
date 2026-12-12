"use strict";

const video = document.querySelector("video");
const startButton = document.querySelector("button");
let source;
let hls;
let error = "";
let lastCommand = 0;
let playRequest = 0;
let position = 0;

function play() {
  const request = ++playRequest;
  video.play().then(() => {
    if (request === playRequest) startButton.hidden = true;
  }).catch((reason) => {
    if (request === playRequest && reason.name === "NotAllowedError") {
      startButton.hidden = false;
    }
  });
}

startButton.addEventListener("click", play);

function startHLS() {
  if (!window.Hls?.isSupported()) {
    error = "hls-unavailable";
    return;
  }
  video.removeAttribute("src");
  video.load();
  hls = new Hls({
    enableWorker: false,
    emeEnabled: false,
    xhrSetup(xhr, address) {
      const url = new URL(address);
      if (url.protocol !== "https:" || url.username || url.password) {
        throw new Error("Invalid media resource");
      }
      xhr.withCredentials = false;
    },
  });
  hls.on(Hls.Events.ERROR, (_, data) => {
    if (data.fatal) error = "hls-error";
  });
  hls.loadSource(source.href);
  hls.attachMedia(video);
}

video.addEventListener("error", () => {
  if (!hls && source && !error && video.error?.code === MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED &&
      !/\.mp4$/i.test(source.pathname)) {
    startHLS(); // Some endpoints serve an HLS manifest without a file extension.
  } else if (video.error) {
    error = error || "media-error";
  }
});

window.moonPlayer = ({ source: address, commands }) => {
  if (!source && !error) {
    try {
      source = new URL(address);
      if (source.protocol !== "https:" || source.username || source.password) throw new Error();
      if (/\.m3u8$/i.test(source.pathname) || /\.m3u8(?:$|[&#])/i.test(source.search)) {
        startHLS();
      } else {
        video.src = source.href;
      }
    } catch {
      error = "invalid-url";
    }
  }

  for (const { id, name, value } of commands) {
    if (id <= lastCommand) continue;
    lastCommand = id;
    switch (name) {
      case "play": play(); break;
      case "pause":
        ++playRequest;
        startButton.hidden = true;
        video.pause();
        break;
      case "seek":
        if (Number.isFinite(video.duration)) video.currentTime = value;
        break;
      case "rate": video.playbackRate = value; break;
    }
  }

  if (!video.seeking) position = video.currentTime;
  return JSON.stringify({
    ready: video.readyState >= HTMLMediaElement.HAVE_METADATA,
    playing: !video.paused && !video.ended,
    ended: video.ended,
    position,
    duration: Number.isFinite(video.duration) ? video.duration : 0,
    error,
  });
};

window.addEventListener("pagehide", () => hls?.destroy(), { once: true });
