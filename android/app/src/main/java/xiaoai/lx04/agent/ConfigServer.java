package xiaoai.lx04.agent;

import android.content.Context;
import android.content.Intent;
import android.provider.Settings;
import android.content.res.AssetManager;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;

/** Serves the built-in configuration page and JSON API on 0.0.0.0:9997 (LAN). */
final class ConfigServer {
    static final int PORT = 9997;
    private static final int MAX_BODY = 2 * 1024 * 1024;
    private static final int MAX_LINE = 8192;

    private final Context context;
    private final AssetManager assets;
    private volatile boolean running;
    private final SetupManager setupManager;
    private ServerSocket serverSocket;

    ConfigServer(Context context) {
        this.context = context.getApplicationContext();
        this.assets = context.getAssets();
        this.setupManager = new SetupManager(this.context);
        ObdScanner.init(this.context);
    }

    synchronized int start() throws IOException {
        if (running) return PORT;
        ServerSocket socket = new ServerSocket();
        socket.setReuseAddress(true);
        socket.bind(new InetSocketAddress("0.0.0.0", PORT));
        serverSocket = socket;
        running = true;
        Thread thread = new Thread(this::acceptLoop, "lx04-config-server");
        thread.setDaemon(true);
        thread.start();
        return PORT;
    }

    synchronized void stop() {
        running = false;
        ServerSocket socket = serverSocket;
        serverSocket = null;
        if (socket != null) {
            try {
                socket.close();
            } catch (IOException ignored) {
            }
        }
    }

    private void acceptLoop() {
        while (running) {
            ServerSocket socket = serverSocket;
            if (socket == null) break;
            try {
                Socket client = socket.accept();
                Thread worker = new Thread(() -> handle(client), "lx04-config-client");
                worker.setDaemon(true);
                worker.start();
            } catch (IOException error) {
                if (!running) break;
            }
        }
    }

    private void handle(Socket client) {
        try (Socket socket = client) {
            socket.setSoTimeout(30_000);
            InputStream input = new BufferedInputStream(socket.getInputStream());
            String requestLine = readLine(input);
            if (requestLine == null) return;
            String[] parts = requestLine.split(" ");
            if (parts.length < 2) {
                writeJson(socket, 400, errorJson("bad request"));
                return;
            }
            String method = parts[0];
            String target = parts[1];
            int contentLength = 0;
            String header;
            while ((header = readLine(input)) != null && !header.isEmpty()) {
                int colon = header.indexOf(':');
                if (colon > 0 && header.substring(0, colon).trim().equalsIgnoreCase("Content-Length")) {
                    try {
                        contentLength = Integer.parseInt(header.substring(colon + 1).trim());
                    } catch (NumberFormatException error) {
                        writeJson(socket, 400, errorJson("bad Content-Length"));
                        return;
                    }
                }
            }
            if (contentLength < 0 || contentLength > MAX_BODY) {
                writeJson(socket, 413, errorJson("body too large"));
                return;
            }
            byte[] body = readBody(input, contentLength);
            String path = target;
            int query = path.indexOf('?');
            if (query >= 0) path = path.substring(0, query);
            try {
                route(socket, method, path, new String(body, StandardCharsets.UTF_8));
            } catch (IllegalArgumentException | JSONException error) {
                writeJson(socket, 400, errorJson(error.getMessage()));
            } catch (IOException error) {
                writeJson(socket, 503, errorJson(error.getMessage()));
            } catch (Exception error) {
                writeJson(socket, 500, errorJson(String.valueOf(error.getMessage())));
            }
        } catch (Exception ignored) {
        }
    }

    private void route(Socket socket, String method, String path, String body) throws Exception {
        if ("GET".equals(method) && ("/".equals(path) || "/index.html".equals(path))) {
            serveAsset(socket, "index.html");
            return;
        }
        if ("GET".equals(method) && ("/obd".equals(path) || "/obd.html".equals(path))) {
            serveAsset(socket, "obd.html");
            return;
        }
        if ("GET".equals(method) && "/api/status".equals(path)) {
            writeJson(socket, 200, statusJson());
            return;
        }
        if ("POST".equals(method) && "/api/auto_start".equals(path)) {
            JSONObject input = parseBody(body);
            boolean enabled = input.optBoolean("enabled", false);
            Prefs.setAutoStart(context, enabled);
            JSONObject out = new JSONObject();
            out.put("ok", true);
            out.put("auto_start", enabled);
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/agent".equals(path)) {
            JSONObject input = parseBody(body);
            String action = input.optString("action", "");
            if ("start".equals(action)) AgentController.startAgent(context);
            else if ("restart".equals(action)) AgentController.restartAgent(context);
            else throw new IllegalArgumentException("未知操作");
            JSONObject out = new JSONObject();
            out.put("ok", true);
            out.put("action", action);
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/adb/authorize".equals(path)) {
            JSONObject out = new JSONObject();
            out.put("adb", AgentController.authorize(context));
            writeJson(socket, 200, out);
            return;
        }
        if ("GET".equals(method) && "/api/config".equals(path)) {
            writeJson(socket, 200, publicConfigJson());
            return;
        }
        if ("POST".equals(method) && "/api/config".equals(path)) {
            JSONObject result = saveConfig(parseBody(body));
            writeJson(socket, 200, result);
            return;
        }
        if ("POST".equals(method) && "/api/setup".equals(path)) {
            writeJson(socket, 200, startSetup(parseBody(body)));
            return;
        }
        if ("GET".equals(method) && "/api/setup/status".equals(path)) {
            writeJson(socket, 200, setupManager.snapshot());
            return;
        }
        if ("POST".equals(method) && "/api/otp".equals(path)) {
            JSONObject input = parseBody(body);
            String code = input.optString("code", "").trim();
            if (code.isEmpty()) throw new IllegalArgumentException("验证码不能为空");
            try {
                setupManager.provideOtp(code);
            } catch (IllegalStateException error) {
                throw new IllegalArgumentException(error.getMessage());
            }
            JSONObject out = new JSONObject();
            out.put("status", "otp_accepted");
            writeJson(socket, 200, out);
            return;
        }
        if ("GET".equals(method) && "/api/obd/config".equals(path)) {
            writeJson(socket, 200, ObdConfig.load(context).publicJson());
            return;
        }
        if ("POST".equals(method) && "/api/obd/config".equals(path)) {
            writeJson(socket, 200, saveObdConfig(parseBody(body)));
            return;
        }
        if ("GET".equals(method) && "/api/obd/status".equals(path)) {
            writeJson(socket, 200, obdStatusJson());
            return;
        }
        if ("POST".equals(method) && "/api/obd/scan".equals(path)) {
            JSONObject out;
            if (!ObdScanner.hasLocationPermission(context)) {
                try {
                    Intent request = new Intent(context, MainActivity.class);
                    request.putExtra(MainActivity.EXTRA_REQUEST_LOCATION, true);
                    request.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
                    context.startActivity(request);
                } catch (Exception ignored) {
                }
                out = new JSONObject();
                out.put("ok", false);
                out.put("permission_required", true);
                out.put("error", "需要定位权限，已在车机屏幕弹出授权请求，允许后重试扫描");
            } else {
                try {
                    ObdScanner.startScan();
                } catch (IllegalStateException error) {
                    throw new IllegalArgumentException(error.getMessage());
                }
                out = ObdScanner.statusJson();
                out.put("ok", true);
            }
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/obd/pair".equals(path)) {
            JSONObject input = parseBody(body);
            String mac = input.optString("mac", "").trim().toUpperCase(java.util.Locale.US);
            String name = input.optString("name", "").trim();
            validateMac(mac, false);
            JSONObject out;
            try {
                out = ObdScanner.pair(mac, name);
            } catch (IllegalStateException | IllegalArgumentException error) {
                throw new IllegalArgumentException(error.getMessage());
            }
            ObdConfig current = ObdConfig.load(context);
            ObdConfig next = new ObdConfig(current.enabled, mac, name, current.haUrl, current.slug,
                    current.token, current.intervalSec, current.startDelaySec);
            ObdConfig.save(context, next);
            ObdManager.restart(context);
            out.put("ok", true);
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/obd/reconnect".equals(path)) {
            ObdManager.restart(context);
            JSONObject out = new JSONObject();
            out.put("ok", true);
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/obd/open_pairing".equals(path)) {
            openSystemPage(Settings.ACTION_BLUETOOTH_SETTINGS, "蓝牙设置");
            JSONObject out = new JSONObject();
            out.put("ok", true);
            writeJson(socket, 200, out);
            return;
        }
        if ("POST".equals(method) && "/api/system/settings".equals(path)) {
            openSystemPage(Settings.ACTION_SETTINGS, "系统设置");
            JSONObject out = new JSONObject();
            out.put("ok", true);
            writeJson(socket, 200, out);
            return;
        }
        writeJson(socket, 404, errorJson("not found"));
    }

    private JSONObject statusJson() throws JSONException {
        AgentController.Status status = AgentController.status(context);
        JSONObject out = new JSONObject();
        out.put("adb", status.adb);
        out.put("agent", status.agent);
        if (!status.error.isEmpty()) out.put("adb_error", status.error);
        out.put("auto_start", Prefs.autoStart(context));
        out.put("adb_key", AgentController.publicKeyLine(context));
        return out;
    }

    private JSONObject publicConfigJson() throws Exception {
        JSONObject cfg = readConfig();
        JSONObject device = parseObject(AgentController.readFile(context, AgentController.DEVICE_PATH));
        String dns = AgentController.readFile(context, AgentController.DNS_PATH).trim();
        JSONObject routing = cfg.optJSONObject("routing");
        if (routing == null) routing = new JSONObject();
        JSONObject out = new JSONObject();
        out.put("configured", cfg.length() > 0);
        out.put("account", cfg.optString("account", ""));
        out.put("has_password", !cfg.optString("password", "").isEmpty());
        out.put("has_openai_key", !cfg.optString("openai_key", "").isEmpty());
        out.put("bot", cfg.optString("bot", "deepseek-flash"));
        out.put("openai_backend", cfg.optString("openai_backend", "https://api.deepseek.com"));
        out.put("prompt", cfg.optString("prompt", ""));
        out.put("use_command", cfg.optBoolean("use_command", true));
        out.put("context_mode", cfg.optString("context_mode", "session"));
        out.put("context_turns", cfg.optInt("context_turns", 20));
        out.put("context_ttl_sec", cfg.optInt("context_ttl_sec", 0));
        out.put("thinking_mode", cfg.optString("thinking_mode", "off"));
        out.put("answer_timeout_sec", cfg.optInt("answer_timeout_sec", 30));
        out.put("speech_max_chars", cfg.optInt("speech_max_chars", 240));
        out.put("wake_after_speech", cfg.optBoolean("wake_after_speech", false));
        JSONArray servers = cfg.optJSONArray("mcp_servers");
        out.put("mcp_servers", servers != null ? servers : new JSONArray());
        String mode = routing.optString("mode", "");
        if (mode.isEmpty()) mode = "auto";
        JSONObject routingOut = new JSONObject();
        routingOut.put("mode", mode);
        routingOut.put("extra_agent", arrayOrEmpty(routing, "extra_agent"));
        routingOut.put("extra_native", arrayOrEmpty(routing, "extra_native"));
        routingOut.put("disable_native", arrayOrEmpty(routing, "disable_native"));
        out.put("routing", routingOut);
        out.put("serial_number", device.optString("serial_number", ""));
        out.put("mac", device.optString("mac", ""));
        out.put("dns", dns);
        out.put("extra_start_command", Prefs.getExtraStartCommand(context));
        return out;
    }

    private JSONObject saveConfig(JSONObject input) throws Exception {
        writeConfigFiles(input);
        JSONObject result = new JSONObject();
        result.put("ok", true);
        try {
            AgentController.restartAgent(context);
            result.put("restarted", true);
        } catch (IOException error) {
            result.put("restarted", false);
            result.put("warning", error.getMessage());
        }
        return result;
    }

    private JSONObject startSetup(JSONObject input) throws Exception {
        String account = input.optString("account", "").trim();
        String password = input.optString("password", "");
        if (account.isEmpty() || password.isEmpty()) {
            throw new IllegalArgumentException("小米账号和密码不能为空");
        }
        String serial = input.optString("serial_number", "").trim();
        String mac = input.optString("mac", "").trim();
        if (serial.isEmpty() && mac.isEmpty()) {
            throw new IllegalArgumentException("序列号和 MAC 至少填写一项");
        }
        String dns = input.optString("dns", "").trim();
        if (!dns.isEmpty()) validateDns(dns);
        writeConfigFiles(input);
        try {
            setupManager.start(account, password, serial, mac,
                    input.optBoolean("use_command", true), input.optBoolean("speak", true));
        } catch (IllegalStateException error) {
            throw new IllegalArgumentException(error.getMessage());
        }
        JSONObject result = new JSONObject();
        result.put("status", "started");
        return result;
    }

    private void writeConfigFiles(JSONObject input) throws Exception {
        if (input.has("extra_start_command")
                && input.optString("extra_start_command", "").trim().length() > 4096) {
            throw new IllegalArgumentException("额外启动命令不能超过 4096 个字符");
        }
        JSONObject cfg = readConfig();
        String account = input.has("account") ? input.optString("account", "").trim() : "";
        if (!account.isEmpty()) cfg.put("account", account);
        String password = input.optString("password", "");
        if (!password.isEmpty()) cfg.put("password", password);
        String apiKey = input.optString("openai_key", "");
        if (!apiKey.isEmpty()) cfg.put("openai_key", apiKey);
        if (input.has("bot")) {
            String bot = input.optString("bot", "").trim();
            if (!bot.isEmpty()) cfg.put("bot", bot);
        }
        if (input.has("openai_backend")) {
            String backend = input.optString("openai_backend", "").trim();
            if (!backend.isEmpty()) cfg.put("openai_backend", backend);
        }
        if (input.has("prompt")) cfg.put("prompt", input.optString("prompt", "").trim());
        if (input.has("use_command")) cfg.put("use_command", input.optBoolean("use_command", false));
        if (input.has("context_mode")) {
            String mode = input.optString("context_mode", "session").trim();
            if (!mode.equals("off") && !mode.equals("session") && !mode.equals("speaker")) {
                throw new IllegalArgumentException("上下文模式无效");
            }
            cfg.put("context_mode", mode);
        }
        if (input.has("context_turns")) {
            int turns = input.optInt("context_turns", 20);
            if (turns == 0) turns = 20;
            if (turns < 1 || turns > 200) throw new IllegalArgumentException("保留轮数必须在 1–200 之间");
            cfg.put("context_turns", turns);
        }
        if (input.has("context_ttl_sec")) {
            int ttl = input.optInt("context_ttl_sec", 0);
            if (ttl < 0) throw new IllegalArgumentException("空闲超时不能为负数");
            cfg.put("context_ttl_sec", ttl);
        }
        if (input.has("thinking_mode")) {
            String mode = input.optString("thinking_mode", "off").trim();
            if (!mode.equals("off") && !mode.equals("low") && !mode.equals("high") && !mode.equals("max")) {
                throw new IllegalArgumentException("思考模式无效");
            }
            cfg.put("thinking_mode", mode);
        }
        if (input.has("answer_timeout_sec")) {
            int timeout = input.optInt("answer_timeout_sec", 30);
            if (timeout == 0) timeout = 30;
            if (timeout < 10 || timeout > 120) throw new IllegalArgumentException("回答超时必须在 10–120 秒之间");
            cfg.put("answer_timeout_sec", timeout);
        }
        if (input.has("speech_max_chars")) {
            int chars = input.optInt("speech_max_chars", 240);
            if (chars == 0) chars = 240;
            if (chars < 20 || chars > 2000) throw new IllegalArgumentException("朗读字数上限必须在 20–2000 之间");
            cfg.put("speech_max_chars", chars);
        }
        if (input.has("wake_after_speech")) {
            cfg.put("wake_after_speech", input.optBoolean("wake_after_speech", false));
        }
        if (input.has("mcp_servers")) {
            JSONArray servers = input.optJSONArray("mcp_servers");
            if (servers == null) throw new IllegalArgumentException("MCP 配置必须是 JSON 数组");
            if (servers.length() > 8) throw new IllegalArgumentException("MCP 服务器最多 8 个");
            cfg.put("mcp_servers", servers);
        }
        if (input.has("routing")) {
            JSONObject incoming = input.optJSONObject("routing");
            if (incoming == null) throw new IllegalArgumentException("路由配置无效");
            String mode = incoming.optString("mode", "auto").trim().toLowerCase();
            if (mode.isEmpty() || mode.equals("auto")) mode = "";
            else if (!mode.equals("agent") && !mode.equals("native")) {
                throw new IllegalArgumentException("路由模式无效");
            }
            JSONObject routing = new JSONObject();
            if (!mode.isEmpty()) routing.put("mode", mode);
            routing.put("extra_agent", cleanArray(incoming.optJSONArray("extra_agent")));
            routing.put("extra_native", cleanArray(incoming.optJSONArray("extra_native")));
            routing.put("disable_native", cleanArray(incoming.optJSONArray("disable_native")));
            cfg.put("routing", routing);
        }
        AgentController.writeFile(context, AgentController.CONFIG_PATH, cfg.toString(2) + "\n");

        JSONObject device = parseObject(AgentController.readFile(context, AgentController.DEVICE_PATH));
        if (input.has("serial_number")) device.put("serial_number", input.optString("serial_number", "").trim());
        if (input.has("mac")) device.put("mac", input.optString("mac", "").trim());
        if (device.length() > 0) {
            AgentController.writeFile(context, AgentController.DEVICE_PATH, device.toString(2) + "\n");
        }
        if (input.has("dns")) {
            String dns = input.optString("dns", "").trim();
            if (dns.isEmpty()) {
                AgentController.deleteFile(context, AgentController.DNS_PATH);
            } else {
                validateDns(dns);
                AgentController.writeFile(context, AgentController.DNS_PATH, dns + "\n");
            }
        }
        if (input.has("extra_start_command")) {
            Prefs.setExtraStartCommand(context, input.optString("extra_start_command", "").trim());
        }
    }

    private JSONObject saveObdConfig(JSONObject input) throws JSONException {
        ObdConfig current = ObdConfig.load(context);
        boolean enabled = input.has("enabled") ? input.optBoolean("enabled", false) : current.enabled;
        String mac = input.has("mac") ? input.optString("mac", "").trim().toUpperCase(java.util.Locale.US) : current.mac;
        validateMac(mac, true);
        String name = input.has("name") ? input.optString("name", "").trim() : current.name;
        String haUrl = input.has("ha_url") ? input.optString("ha_url", "").trim() : current.haUrl;
        while (haUrl.endsWith("/")) haUrl = haUrl.substring(0, haUrl.length() - 1);
        if (haUrl.isEmpty()) haUrl = ObdConfig.DEFAULT_HA_URL;
        if (!haUrl.startsWith("http://") && !haUrl.startsWith("https://")) {
            throw new IllegalArgumentException("HA 地址必须以 http:// 或 https:// 开头");
        }
        String slug = input.has("slug") ? input.optString("slug", "").trim().toLowerCase(java.util.Locale.US) : current.slug;
        if (slug.isEmpty()) slug = ObdConfig.DEFAULT_SLUG;
        if (!slug.matches("[a-z0-9_-]+")) {
            throw new IllegalArgumentException("车辆 slug 只能包含字母、数字、- 和 _");
        }
        int interval = input.has("interval_sec") ? input.optInt("interval_sec", ObdConfig.DEFAULT_INTERVAL_SEC) : current.intervalSec;
        if (interval < 2 || interval > 600) {
            throw new IllegalArgumentException("上传间隔必须在 2–600 秒之间");
        }
        int startDelay = input.has("start_delay_sec") ? input.optInt("start_delay_sec", ObdConfig.DEFAULT_START_DELAY_SEC) : current.startDelaySec;
        if (startDelay < 0 || startDelay > 600) {
            throw new IllegalArgumentException("启动延迟必须在 0–600 秒之间");
        }
        String token = current.token;
        if (input.has("token")) {
            String supplied = input.optString("token", "").trim();
            if (!supplied.isEmpty()) token = supplied;
        }
        if (input.optBoolean("clear_token", false)) token = "";
        ObdConfig next = new ObdConfig(enabled, mac, name, haUrl, slug, token, interval, startDelay);
        ObdConfig.save(context, next);
        ObdManager.restart(context);
        JSONObject out = next.publicJson();
        out.put("ok", true);
        out.put("restarted", true);
        return out;
    }

    private JSONObject obdStatusJson() throws JSONException {
        ObdConfig cfg = ObdConfig.load(context);
        JSONObject out = cfg.publicJson();
        ObdManager.putStatus(context, out);
        JSONObject scanner = ObdScanner.statusJson();
        java.util.Iterator<String> keys = scanner.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            out.put(key, scanner.get(key));
        }
        return out;
    }

    private static void validateMac(String mac, boolean allowEmpty) {
        if (mac.isEmpty()) {
            if (allowEmpty) return;
            throw new IllegalArgumentException("蓝牙 MAC 地址不能为空");
        }
        if (!mac.matches("(?i)^([0-9a-f]{2}:){5}[0-9a-f]{2}$")) {
            throw new IllegalArgumentException("蓝牙 MAC 地址格式应为 AA:BB:CC:DD:EE:FF");
        }
    }

    private void openSystemPage(String action, String label) {
        try {
            Intent intent = new Intent(action);
            intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            context.startActivity(intent);
        } catch (Exception error) {
            throw new IllegalArgumentException("无法打开" + label + "页面");
        }
    }

    private void serveAsset(Socket socket, String name) throws IOException {
        byte[] page;
        try (InputStream input = assets.open(name)) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[4096];
            int read;
            while ((read = input.read(buffer)) >= 0) out.write(buffer, 0, read);
            page = out.toByteArray();
        }
        respond(socket, 200, "text/html; charset=utf-8", page);
    }

    private JSONObject readConfig() throws IOException, JSONException {
        return parseObject(AgentController.readFile(context, AgentController.CONFIG_PATH));
    }

    private static JSONObject parseBody(String body) throws JSONException {
        return body == null || body.trim().isEmpty() ? new JSONObject() : new JSONObject(body);
    }

    private static JSONObject parseObject(String text) throws JSONException {
        return text == null || text.trim().isEmpty() ? new JSONObject() : new JSONObject(text);
    }

    private static JSONArray arrayOrEmpty(JSONObject object, String key) {
        JSONArray value = object.optJSONArray(key);
        return value != null ? value : new JSONArray();
    }

    private static JSONArray cleanArray(JSONArray input) {
        JSONArray out = new JSONArray();
        if (input == null) return out;
        for (int index = 0; index < input.length(); index++) {
            String value = input.optString(index, "").trim();
            if (!value.isEmpty()) out.put(value);
        }
        return out;
    }

    private static void validateDns(String dns) {
        int colon = dns.lastIndexOf(':');
        if (colon <= 0 || colon == dns.length() - 1) throw new IllegalArgumentException("DNS 格式应为 IP:端口");
        String portText = dns.substring(colon + 1);
        int port;
        try {
            port = Integer.parseInt(portText);
        } catch (NumberFormatException error) {
            throw new IllegalArgumentException("DNS 端口无效");
        }
        if (port < 1 || port > 65535) throw new IllegalArgumentException("DNS 端口无效");
    }

    private static JSONObject errorJson(String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("error", message == null ? "error" : message);
        } catch (JSONException ignored) {
        }
        return out;
    }

    private static String readLine(InputStream input) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int value;
        while ((value = input.read()) >= 0) {
            if (value == '\n') {
                byte[] bytes = out.toByteArray();
                int length = bytes.length;
                if (length > 0 && bytes[length - 1] == '\r') length--;
                return new String(bytes, 0, length, StandardCharsets.UTF_8);
            }
            if (out.size() >= MAX_LINE) throw new IOException("HTTP line too long");
            out.write(value);
        }
        return out.size() == 0 ? null : out.toString("UTF-8");
    }

    private static byte[] readBody(InputStream input, int length) throws IOException {
        byte[] body = new byte[length];
        int offset = 0;
        while (offset < length) {
            int read = input.read(body, offset, length - offset);
            if (read < 0) throw new IOException("request body truncated");
            offset += read;
        }
        return body;
    }

    private static void writeJson(Socket socket, int status, JSONObject value) throws IOException {
        respond(socket, status, "application/json; charset=utf-8", value.toString().getBytes(StandardCharsets.UTF_8));
    }

    private static void respond(Socket socket, int status, String contentType, byte[] body) throws IOException {
        String reason;
        switch (status) {
            case 200: reason = "OK"; break;
            case 400: reason = "Bad Request"; break;
            case 404: reason = "Not Found"; break;
            case 413: reason = "Payload Too Large"; break;
            case 503: reason = "Service Unavailable"; break;
            default: reason = "Error"; break;
        }
        String head = "HTTP/1.1 " + status + " " + reason + "\r\n" +
                "Content-Type: " + contentType + "\r\n" +
                "Cache-Control: no-store\r\n" +
                "Content-Length: " + body.length + "\r\n" +
                "Connection: close\r\n\r\n";
        OutputStream out = socket.getOutputStream();
        out.write(head.getBytes(StandardCharsets.US_ASCII));
        out.write(body);
        out.flush();
    }
}
