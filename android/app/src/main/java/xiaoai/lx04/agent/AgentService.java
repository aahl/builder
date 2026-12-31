package xiaoai.lx04.agent;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;

/** Keeps the built-in configuration server alive in the background with a low-priority notification. */
public class AgentService extends Service {
    static final String CHANNEL_ID = "lx04_agent_service";
    private static final int NOTIFICATION_ID = 1001;
    private static final String TAG = "LX04Agent";

    private static final long WATCHDOG_INTERVAL_MS = 30_000;

    private ConfigServer server;
    private volatile boolean startRetrying;
    private volatile boolean destroyed;
    private Thread watchdogThread;

    static void ensureStarted(Context context) {
        Intent intent = new Intent(context, AgentService.class);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.startForegroundService(intent);
        } else {
            context.startService(intent);
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        createChannel();
        startForeground(NOTIFICATION_ID, buildNotification());
        ObdScanner.init(this);
        try {
            server = new ConfigServer(this);
            server.start();
        } catch (Exception error) {
            Log.w(TAG, "config server failed", error);
        }
        ObdManager.start(this);
        runExtraStartCommand();
        startWatchdog();
    }

    /** Periodic check so a stopped agent (or supervisor) is restarted even after the boot window. */
    private void startWatchdog() {
        if (watchdogThread != null) return;
        watchdogThread = new Thread(() -> {
            while (!destroyed) {
                try {
                    Thread.sleep(WATCHDOG_INTERVAL_MS);
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                    return;
                }
                if (destroyed || !Prefs.autoStart(this)) continue;
                try {
                    AgentController.Status status = AgentController.status(this);
                    if ("READY".equals(status.adb) && status.agent.startsWith("running:")) continue;
                    if ("READY".equals(status.adb) && status.agent.startsWith("disabled")) continue;
                    Log.i(TAG, "watchdog: agent=" + status.agent + " adb=" + status.adb);
                    AgentController.startAgent(this);
                    Log.i(TAG, "watchdog: agent start requested");
                } catch (Exception error) {
                    Log.w(TAG, "watchdog: start failed", error);
                }
            }
        }, "lx04-watchdog");
        watchdogThread.setDaemon(true);
        watchdogThread.start();
    }

    private void runExtraStartCommand() {
        final String command = Prefs.getExtraStartCommand(this);
        if (command.isEmpty()) return;
        final Context app = getApplicationContext();
        new Thread(() -> {
            for (int attempt = 0; attempt < 60 && !destroyed; attempt++) {
                try {
                    String output = AgentController.runShellCommand(app, command);
                    if (output.length() > 300) output = output.substring(0, 300) + "…";
                    Log.i(TAG, "extra start command ok: " + output);
                    return;
                } catch (Exception error) {
                    Log.w(TAG, "extra start command failed (attempt " + (attempt + 1) + ")", error);
                }
                try {
                    Thread.sleep(2000);
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                    return;
                }
            }
        }, "lx04-extra-start").start();
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        ObdManager.start(this);
        if (Prefs.autoStart(this)) startAgentWithRetry();
        return START_STICKY;
    }

    /** adbd may not be ready yet right after boot; retry for a couple of minutes. */
    private void startAgentWithRetry() {
        if (startRetrying) return;
        startRetrying = true;
        final Context app = getApplicationContext();
        new Thread(() -> {
            try {
                for (int attempt = 0; attempt < 60 && !destroyed; attempt++) {
                    if (!Prefs.autoStart(app)) return;
                    try {
                        AgentController.startAgent(app);
                        Log.i(TAG, "agent start requested");
                        return;
                    } catch (Exception error) {
                        Log.w(TAG, "agent start failed (attempt " + (attempt + 1) + ")", error);
                    }
                    try {
                        Thread.sleep(2000);
                    } catch (InterruptedException error) {
                        Thread.currentThread().interrupt();
                        return;
                    }
                }
            } finally {
                startRetrying = false;
            }
        }, "lx04-start").start();
    }

    @Override
    public void onDestroy() {
        destroyed = true;
        if (watchdogThread != null) {
            watchdogThread.interrupt();
            watchdogThread = null;
        }
        ObdManager.stop();
        if (server != null) {
            server.stop();
            server = null;
        }
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    private void createChannel() {
        NotificationManager manager = getSystemService(NotificationManager.class);
        if (manager == null) return;
        NotificationChannel channel = new NotificationChannel(CHANNEL_ID, "配置服务",
                NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        channel.setSound(null, null);
        manager.createNotificationChannel(channel);
    }

    private Notification buildNotification() {
        Intent open = new Intent(this, MainActivity.class);
        PendingIntent pending = PendingIntent.getActivity(this, 0, open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_launcher)
                .setContentTitle(getString(R.string.app_name))
                .setContentText("配置服务运行中")
                .setContentIntent(pending)
                .setOngoing(true)
                .build();
    }
}
