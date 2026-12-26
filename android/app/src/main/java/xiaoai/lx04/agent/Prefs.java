package xiaoai.lx04.agent;

import android.content.Context;

final class Prefs {
    private static final String FILE = "lx04_agent";
    private static final String AUTO_START = "auto_start";
    private static final String EXTRA_START_COMMAND = "extra_start_command";

    private Prefs() {}

    static boolean autoStart(Context context) {
        return context.getSharedPreferences(FILE, Context.MODE_PRIVATE).getBoolean(AUTO_START, true);
    }

    static void setAutoStart(Context context, boolean enabled) {
        context.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit().putBoolean(AUTO_START, enabled).apply();
    }

    static String getExtraStartCommand(Context context) {
        return context.getSharedPreferences(FILE, Context.MODE_PRIVATE)
                .getString(EXTRA_START_COMMAND, "").trim();
    }

    static void setExtraStartCommand(Context context, String command) {
        context.getSharedPreferences(FILE, Context.MODE_PRIVATE).edit()
                .putString(EXTRA_START_COMMAND, command == null ? "" : command.trim()).apply();
    }
}
