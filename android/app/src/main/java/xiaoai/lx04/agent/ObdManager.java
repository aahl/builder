package xiaoai.lx04.agent;

import android.content.Context;
import android.os.SystemClock;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.UnsupportedEncodingException;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/** Connects to the OBD adapter, polls read-only PIDs and uploads them to HA as Torque Pro does. */
final class ObdManager {
    static final class Reading {
        final String pid;
        final String name;
        final String unit;
        final double value;
        final long updatedAt;

        Reading(String pid, String name, String unit, double value, long updatedAt) {
            this.pid = pid;
            this.name = name;
            this.unit = unit;
            this.value = value;
            this.updatedAt = updatedAt;
        }
    }

    private static final Object LOCK = new Object();
    private static Worker current;

    private ObdManager() {}

    static void start(Context context) {
        synchronized (LOCK) {
            if (current != null && current.active) return;
            ObdConfig cfg = ObdConfig.load(context.getApplicationContext());
            if (!cfg.enabled) return;
            Worker worker = new Worker(context.getApplicationContext());
            current = worker;
            Thread thread = new Thread(worker, "lx04-obd");
            thread.setDaemon(true);
            worker.thread = thread;
            thread.start();
        }
    }

    static void stop() {
        synchronized (LOCK) {
            if (current != null) {
                current.stop();
                current = null;
            }
        }
    }

    static void restart(Context context) {
        stop();
        start(context);
    }

    static void putStatus(Context context, JSONObject out) throws JSONException {
        ObdConfig cfg = ObdConfig.load(context);
        out.put("enabled", cfg.enabled);
        out.put("device_mac", cfg.mac);
        out.put("device_name", cfg.name);
        out.put("endpoint", cfg.endpoint());
        Worker worker;
        synchronized (LOCK) {
            worker = current;
        }
        if (worker == null) {
            out.put("connected", false);
            out.put("last_error", cfg.enabled ? "OBD 线程未运行" : "");
            out.put("values", new JSONObject());
            return;
        }
        out.put("connected", worker.connected);
        out.put("last_error", worker.lastError);
        out.put("last_poll_ms", worker.lastPollMs);
        out.put("last_upload_ms", worker.lastUploadMs);
        out.put("last_upload_ok", worker.lastUploadOk);
        out.put("last_upload_status", worker.lastUploadMessage);
        JSONObject values = new JSONObject();
        List<Reading> copy;
        synchronized (worker.values) {
            copy = new ArrayList<>(worker.values.values());
        }
        long now = System.currentTimeMillis();
        for (Reading reading : copy) {
            JSONObject item = new JSONObject();
            item.put("pid", reading.pid);
            item.put("name", reading.name);
            item.put("unit", reading.unit);
            item.put("value", reading.value);
            item.put("updated_at", reading.updatedAt);
            item.put("age_sec", Math.max(0, (now - reading.updatedAt) / 1000));
            values.put(reading.pid, item);
        }
        out.put("values", values);
    }

    private static final class Worker implements Runnable {
        private final Context app;
        volatile boolean active = true;
        private volatile Elm327Client client;
        volatile boolean connected;
        volatile String lastError = "";
        volatile long lastPollMs;
        volatile long lastUploadMs;
        volatile boolean lastUploadOk;
        volatile String lastUploadMessage = "";
        final Map<String, Reading> values = Collections.synchronizedMap(new LinkedHashMap<String, Reading>());

        volatile Thread thread;

        Worker(Context app) {
            this.app = app;
        }

        void stop() {
            active = false;
            Thread workerThread = thread;
            if (workerThread != null) workerThread.interrupt();
            Elm327Client running = client;
            if (running != null) running.close();
        }

        @Override
        public void run() {
            ObdConfig initial = ObdConfig.load(app);
            if (!initial.enabled) {
                active = false;
                return;
            }
            if (initial.startDelaySec > 0) {
                lastError = "延迟 " + initial.startDelaySec + " 秒后启动";
                sleepActive(initial.startDelaySec * 1000L);
                if (active) lastError = "";
            }
            while (active) {
                ObdConfig cfg = ObdConfig.load(app);
                if (!cfg.enabled) {
                    active = false;
                    break;
                }
                if (cfg.mac.isEmpty()) {
                    lastError = "未选择 OBD 设备";
                    sleepActive(2000);
                    continue;
                }
                Elm327Client connection = new Elm327Client(cfg.mac);
                client = connection;
                try {
                    connection.connect();
                    connection.init();
                    java.util.List<ObdPids.Pid> pids = ObdPids.detectSupported(connection);
                    connected = true;
                    lastError = "";
                    int index = 0;
                    long lastUpload = 0;
                    while (active) {
                        ObdConfig live = ObdConfig.load(app);
                        if (!live.enabled) {
                            active = false;
                            break;
                        }
                        if (!live.mac.equals(cfg.mac)) break;
                        ObdPids.Pid pid = pids.get(index % pids.size());
                        index++;
                        byte[] data = connection.query(pid.id);
                        if (data != null) {
                            Double value = ObdPids.decode(pid.id, data);
                            if (value != null && !value.isNaN() && !value.isInfinite()) {
                                values.put(pid.id, new Reading(pid.id, pid.name, pid.unit, value, System.currentTimeMillis()));
                                lastPollMs = System.currentTimeMillis();
                            }
                        }
                        long now = SystemClock.elapsedRealtime();
                        if (!values.isEmpty() &&
                                (lastUpload == 0 || now - lastUpload >= Math.max(2, live.intervalSec) * 1000L)) {
                            upload(live, snapshot());
                            lastUpload = now;
                        }
                        sleepActive(30);
                    }
                } catch (Exception error) {
                    if (active) lastError = String.valueOf(error.getMessage());
                } finally {
                    connected = false;
                    connection.close();
                    if (client == connection) client = null;
                }
                if (active) sleepActive(3000);
            }
        }

        private List<Reading> snapshot() {
            synchronized (values) {
                return new ArrayList<>(values.values());
            }
        }

        private void upload(ObdConfig cfg, List<Reading> readings) {
            HttpURLConnection connection = null;
            try {
                URL url = new URL(cfg.endpoint());
                connection = (HttpURLConnection) url.openConnection();
                connection.setConnectTimeout(5000);
                connection.setReadTimeout(5000);
                connection.setRequestMethod("POST");
                connection.setDoOutput(true);
                connection.setRequestProperty("Content-Type", "application/x-www-form-urlencoded; charset=utf-8");
                if (!cfg.token.isEmpty()) connection.setRequestProperty("Authorization", "Bearer " + cfg.token);
                StringBuilder body = new StringBuilder();
                for (Reading reading : readings) {
                    String suffix = reading.pid;
                    addParam(body, "k" + suffix, formatValue(reading.value));
                    addParam(body, "userFullName" + suffix, reading.name);
                    addParam(body, "userShortName" + suffix, reading.name);
                    addParam(body, "userUnit" + suffix, reading.unit);
                }
                byte[] bytes = body.toString().getBytes(StandardCharsets.UTF_8);
                try (OutputStream out = connection.getOutputStream()) {
                    out.write(bytes);
                }
                int code = connection.getResponseCode();
                InputStream stream = code >= 200 && code < 300 ? connection.getInputStream() : connection.getErrorStream();
                String response = "";
                if (stream != null) {
                    try (InputStream in = stream) {
                        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
                        byte[] chunk = new byte[512];
                        int read;
                        while ((read = in.read(chunk)) >= 0) buffer.write(chunk, 0, read);
                        response = new String(buffer.toByteArray(), StandardCharsets.UTF_8).trim();
                    }
                }
                if (code >= 200 && code < 300) {
                    lastUploadOk = true;
                    lastUploadMessage = "HTTP " + code + (response.isEmpty() ? "" : " " + response);
                } else {
                    lastUploadOk = false;
                    lastUploadMessage = "HTTP " + code + (response.isEmpty() ? "" : " " + response);
                }
            } catch (Exception error) {
                lastUploadOk = false;
                lastUploadMessage = "上传失败: " + error.getMessage();
            } finally {
                if (connection != null) connection.disconnect();
                lastUploadMs = System.currentTimeMillis();
            }
        }

        private void sleepActive(long millis) {
            long end = System.currentTimeMillis() + millis;
            while (active && System.currentTimeMillis() < end) {
                try {
                    Thread.sleep(100);
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                    active = false;
                }
            }
        }
    }

    private static String formatValue(double value) {
        if (Math.abs(value - Math.rint(value)) < 0.005) return String.valueOf(Math.round(value));
        String text = String.format(Locale.US, "%.2f", value);
        if (text.contains(".")) {
            text = text.replaceAll("0+$", "").replaceAll("\\.$", "");
        }
        return text;
    }

    private static void addParam(StringBuilder body, String key, String value) {
        if (body.length() > 0) body.append('&');
        body.append(encode(key)).append('=').append(encode(value));
    }

    private static String encode(String value) {
        try {
            return URLEncoder.encode(value, "UTF-8");
        } catch (UnsupportedEncodingException error) {
            return value;
        }
    }
}
