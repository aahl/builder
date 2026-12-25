package xiaoai.lx04.agent;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONException;
import org.json.JSONObject;

/** SharedPreferences-backed settings for the OBD bridge. */
final class ObdConfig {
    private static final String FILE = "lx04_agent";
    private static final String KEY_ENABLED = "obd_enabled";
    private static final String KEY_MAC = "obd_mac";
    private static final String KEY_NAME = "obd_name";
    private static final String KEY_HA_URL = "obd_ha_url";
    private static final String KEY_SLUG = "obd_slug";
    private static final String KEY_TOKEN = "obd_token";
    private static final String KEY_INTERVAL = "obd_interval_sec";
    private static final String KEY_START_DELAY = "obd_start_delay_sec";

    static final String DEFAULT_HA_URL = "http://192.168.26.123";
    static final String DEFAULT_SLUG = "lxone";
    static final int DEFAULT_INTERVAL_SEC = 10;
    static final int DEFAULT_START_DELAY_SEC = 0;

    final boolean enabled;
    final String mac;
    final String name;
    final String haUrl;
    final String slug;
    final String token;
    final int intervalSec;
    final int startDelaySec;

    ObdConfig(boolean enabled, String mac, String name, String haUrl, String slug, String token, int intervalSec,
              int startDelaySec) {
        this.enabled = enabled;
        this.mac = mac == null ? "" : mac.trim();
        this.name = name == null ? "" : name.trim();
        this.haUrl = haUrl == null ? DEFAULT_HA_URL : haUrl.trim();
        this.slug = slug == null ? DEFAULT_SLUG : slug.trim();
        this.token = token == null ? "" : token.trim();
        this.intervalSec = intervalSec;
        this.startDelaySec = startDelaySec;
    }

    static ObdConfig load(Context context) {
        SharedPreferences prefs = context.getSharedPreferences(FILE, Context.MODE_PRIVATE);
        String haUrl = prefs.getString(KEY_HA_URL, DEFAULT_HA_URL).trim();
        if (haUrl.isEmpty()) haUrl = DEFAULT_HA_URL;
        String slug = prefs.getString(KEY_SLUG, DEFAULT_SLUG).trim();
        if (slug.isEmpty()) slug = DEFAULT_SLUG;
        int interval = prefs.getInt(KEY_INTERVAL, DEFAULT_INTERVAL_SEC);
        if (interval < 2 || interval > 600) interval = DEFAULT_INTERVAL_SEC;
        int startDelay = prefs.getInt(KEY_START_DELAY, DEFAULT_START_DELAY_SEC);
        if (startDelay < 0 || startDelay > 600) startDelay = DEFAULT_START_DELAY_SEC;
        return new ObdConfig(
                prefs.getBoolean(KEY_ENABLED, false),
                prefs.getString(KEY_MAC, ""),
                prefs.getString(KEY_NAME, ""),
                haUrl,
                slug,
                prefs.getString(KEY_TOKEN, ""),
                interval,
                startDelay);
    }

    static void save(Context context, ObdConfig cfg) {
        context.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit()
                .putBoolean(KEY_ENABLED, cfg.enabled)
                .putString(KEY_MAC, cfg.mac)
                .putString(KEY_NAME, cfg.name)
                .putString(KEY_HA_URL, cfg.haUrl)
                .putString(KEY_SLUG, cfg.slug)
                .putString(KEY_TOKEN, cfg.token)
                .putInt(KEY_INTERVAL, cfg.intervalSec)
                .putInt(KEY_START_DELAY, cfg.startDelaySec)
                .apply();
    }

    String endpoint() {
        String base = haUrl;
        while (base.endsWith("/")) base = base.substring(0, base.length() - 1);
        return base + "/api/torque-" + slug;
    }

    JSONObject publicJson() throws JSONException {
        JSONObject out = new JSONObject();
        out.put("enabled", enabled);
        out.put("mac", mac);
        out.put("name", name);
        out.put("ha_url", haUrl);
        out.put("slug", slug);
        out.put("interval_sec", intervalSec);
        out.put("start_delay_sec", startDelaySec);
        out.put("token_configured", !token.isEmpty());
        out.put("endpoint", endpoint());
        return out;
    }
}
