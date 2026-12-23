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

    private ConfigServer server;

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
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        ObdManager.start(this);
        if (Prefs.autoStart(this)) {
            final Context app = getApplicationContext();
            new Thread(() -> {
                try {
                    AgentController.startAgent(app);
                } catch (Exception error) {
                    Log.w(TAG, "agent start failed", error);
                }
            }, "lx04-start").start();
        }
        return START_STICKY;
    }

    @Override
    public void onDestroy() {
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
