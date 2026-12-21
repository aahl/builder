package xiaoai.lx04.agent;

import android.content.Context;

final class Prefs {
    private static final String FILE = "lx04_agent";
    private static final String AUTO_START = "auto_start";

    private Prefs() {}

    static boolean autoStart(Context context) {
        return context.getSharedPreferences(FILE, Context.MODE_PRIVATE).getBoolean(AUTO_START, true);
    }

    static void setAutoStart(Context context, boolean enabled) {
        context.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit().putBoolean(AUTO_START, enabled).apply();
    }
}
