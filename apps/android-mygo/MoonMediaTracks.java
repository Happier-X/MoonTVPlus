package dev.mygo;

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
// No second decoder, reflection, or retained Activity/player references.
final class MoonMediaTracks {
    private MoonMediaTracks() {}

    private static void collect(View root, List<MediaPlayer> players) {
        if (!root.isShown()) return;
        if (root instanceof PlayerView) {
            PlayerView view = (PlayerView) root;
            if (view.getReady()) players.add(view.getPlayer());
        } else if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) collect(group.getChildAt(i), players);
        }
    }

    static JSONObject audioTracks(View decor, JSONObject selection) throws JSONException {
        List<MediaPlayer> players = new ArrayList<>();
        collect(decor, players);
        if (players.size() != 1) throw new IllegalStateException("No unique active player");
        MediaPlayer player = players.get(0);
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
