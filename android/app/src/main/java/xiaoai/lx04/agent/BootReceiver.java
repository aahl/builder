package xiaoai.lx04.agent;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.util.Log;

/** Starts lx04-agent after boot through the local ADB shell when auto-start is enabled. */
public class BootReceiver extends BroadcastReceiver {
    private static final String TAG = "LX04Agent";

    @Override
    public void onReceive(Context context, Intent intent) {
        if (!Intent.ACTION_BOOT_COMPLETED.equals(intent.getAction())) return;
        if (!Prefs.autoStart(context)) return;
        final Context app = context.getApplicationContext();
        final PendingResult pending = goAsync();
        new Thread(() -> {
            try {
                AgentController.startAgent(app);
            } catch (Exception error) {
                Log.w(TAG, "boot start failed", error);
            } finally {
                pending.finish();
            }
        }, "lx04-boot-start").start();
    }
}
