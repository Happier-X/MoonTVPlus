package dev.mygo;

import android.graphics.Bitmap;
import android.media.MediaPlayer;
import android.view.View;
import android.view.ViewGroup;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

// MyGo beta.8 compiles the official Kotlin PlayerView into this JVM package.
// Use its getter directly, so an incompatible upgrade fails at build time.
// Ignore the 2dp prebuffer surface when selecting the current player.
final class MoonMediaTracks {
    private MoonMediaTracks() {}

    private static void collect(View root, List<PlayerView> players) {
        if (!root.isShown()) return;
        if (root instanceof PlayerView) {
            PlayerView view = (PlayerView) root;
            if (view.getReady() && view.getWidth() > 8 * view.getResources().getDisplayMetrics().density) players.add(view);
        } else if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) collect(group.getChildAt(i), players);
        }
    }

    private static PlayerView current(View decor) {
        List<PlayerView> players = new ArrayList<>();
        collect(decor, players);
        if (players.size() != 1) throw new IllegalStateException("No unique active player");
        return players.get(0);
    }

    static MoonRender bindRenderer(View decor, int key) {
        PlayerView active = current(decor);
        return new MoonRender(key, active, active.getPlayer());
    }

    static View activeVideo(View decor) {
        return current(decor);
    }

    static int videoAspect(View decor) {
        MediaPlayer player = current(decor).getPlayer();
        int w = player.getVideoWidth(), h = player.getVideoHeight();
        if (w <= 0 || h <= 0) throw new IllegalStateException("No video size");
        return Math.max(420, Math.min(2380, (int) (w * 1000L / h)));
    }

    static Bitmap captureFrame(View decor) {
        PlayerView view = current(decor);
        int width = view.getWidth(), height = view.getHeight();
        if (!view.isAvailable() || height <= 0) throw new IllegalStateException("No frame");
        // Bound the one-shot readback on high-density displays.
        double scale = Math.min(1.0, 1920.0 / Math.max(width, height));
        Bitmap frame = view.getBitmap(Math.max(1, (int)(width * scale)), Math.max(1, (int)(height * scale)));
        if (frame == null) throw new IllegalStateException("No frame");
        return frame;
    }

    static void watchBuffer(View decor, MediaPlayer.OnBufferingUpdateListener listener) {
        PlayerView view = current(decor);
        // The stock ticker sleeps when paused. Report the decoder position
        // immediately after seek, including while paused.
        view.getPlayer().setOnSeekCompleteListener(player -> {
            if (view.isShown() && view.getReady()) view.send();
        });
        view.getPlayer().setOnBufferingUpdateListener(listener);
    }

    static JSONObject audioTracks(View decor, JSONObject selection) throws JSONException {
        MediaPlayer player = current(decor).getPlayer();
        int generation = System.identityHashCode(player);
        MediaPlayer.TrackInfo[] tracks = player.getTrackInfo();
        int audio = MediaPlayer.TrackInfo.MEDIA_TRACK_TYPE_AUDIO;
        if (selection.has("index")) {
            int index = selection.getInt("index");
            if (selection.getInt("generation") != generation || index < 0 ||
                    index >= tracks.length || tracks[index].getTrackType() != audio) {
                throw new IllegalArgumentException("Stale audio selection");
            }
            player.selectTrack(index);
        }
        int selected = player.getSelectedTrack(audio);
        JSONArray list = new JSONArray();
        for (int i = 0; i < tracks.length; i++) {
            if (tracks[i].getTrackType() != audio) continue;
            list.put(new JSONObject().put("index", i).put("language", tracks[i].getLanguage())
                    .put("selected", selected == i));
        }
        return new JSONObject().put("generation", generation).put("tracks", list);
    }
}
