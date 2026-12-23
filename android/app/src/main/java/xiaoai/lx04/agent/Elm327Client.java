package xiaoai.lx04.agent;

import android.bluetooth.BluetoothAdapter;
import android.bluetooth.BluetoothDevice;
import android.bluetooth.BluetoothSocket;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Locale;
import java.util.UUID;

/** Minimal ELM327 client over Bluetooth RFCOMM/SPP for the MOBD adapter. */
final class Elm327Client {
    private static final String TAG = "LX04Obd";
    private static final UUID SPP_UUID = UUID.fromString("00001101-0000-1000-8000-00805F9B34FB");

    private final String mac;
    private BluetoothSocket socket;
    private InputStream input;
    private OutputStream output;

    Elm327Client(String mac) {
        this.mac = mac;
    }

    void connect() throws IOException {
        BluetoothAdapter adapter = BluetoothAdapter.getDefaultAdapter();
        if (adapter == null) throw new IOException("没有蓝牙适配器");
        if (!adapter.isEnabled()) throw new IOException("蓝牙未开启");
        if (adapter.isDiscovering()) adapter.cancelDiscovery();
        BluetoothDevice device;
        try {
            device = adapter.getRemoteDevice(mac);
        } catch (IllegalArgumentException error) {
            throw new IOException("蓝牙 MAC 地址无效");
        }
        socket = device.createRfcommSocketToServiceRecord(SPP_UUID);
        try {
            socket.connect();
        } catch (IOException error) {
            closeQuietly();
            throw new IOException("连接 OBD 设备失败: " + error.getMessage());
        }
        input = socket.getInputStream();
        output = socket.getOutputStream();
        Log.i(TAG, "SPP connected " + mac);
    }

    void init() throws IOException {
        String banner = command("ATZ", 5000);
        if (banner.trim().isEmpty()) throw new IOException("OBD 适配器无响应");
        sleep(500);
        command("ATD", 1500);
        sleep(150);
        command("ATE0", 1500);
        sleep(150);
        command("ATL0", 1500);
        sleep(150);
        command("ATS0", 1500);
        sleep(150);
        command("ATH0", 1500);
        sleep(150);
        command("ATSP0", 2000);
        sleep(200);
        Log.i(TAG, "ELM init done");
    }

    byte[] query(String pid) throws IOException {
        String response = command("01" + pid.toUpperCase(Locale.US), 5000);
        byte[] data = parseResponse(response, pid);
        if (data == null) Log.w(TAG, "no data for PID " + pid + ": " + preview(response));
        return data;
    }

    private String command(String command, long timeoutMs) throws IOException {
        if (output == null) throw new IOException("未连接");
        try {
            output.write((command + "\r").getBytes(StandardCharsets.US_ASCII));
            output.flush();
        } catch (IOException error) {
            throw new IOException("发送 OBD 命令失败: " + error.getMessage());
        }
        String response = readPrompt(timeoutMs).trim();
        Log.i(TAG, "tx=" + command + " rx=" + preview(response));
        return response;
    }

    private static void sleep(long millis) throws IOException {
        try {
            Thread.sleep(millis);
        } catch (InterruptedException error) {
            Thread.currentThread().interrupt();
            throw new IOException("OBD 初始化被中断");
        }
    }

    private static String preview(String text) {
        if (text == null) return "";
        String flat = text.replace('\r', '|').replace('\n', '|');
        return flat.length() > 160 ? flat.substring(0, 160) + "..." : flat;
    }

    private String readPrompt(long timeoutMs) throws IOException {
        ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        long deadline = System.currentTimeMillis() + timeoutMs;
        byte[] temp = new byte[256];
        while (System.currentTimeMillis() < deadline) {
            int available = input.available();
            if (available > 0) {
                int read = input.read(temp, 0, Math.min(available, temp.length));
                if (read > 0) {
                    buffer.write(temp, 0, read);
                    byte[] bytes = buffer.toByteArray();
                    for (int i = bytes.length - 1; i >= 0; i--) {
                        byte c = bytes[i];
                        if (c == '\r' || c == '\n' || c == ' ') continue;
                        if (c == '>') return new String(bytes, StandardCharsets.US_ASCII);
                        break;
                    }
                }
            }
            try {
                Thread.sleep(10);
            } catch (InterruptedException error) {
                Thread.currentThread().interrupt();
                throw new IOException("OBD 读取被中断");
            }
        }
        String partial = new String(buffer.toByteArray(), StandardCharsets.US_ASCII).trim();
        throw new IOException("OBD 响应超时: " + preview(partial));
    }

    private static byte[] parseResponse(String response, String pid) {
        if (response == null || response.isEmpty()) return null;
        String needle = "41" + pid.toUpperCase(Locale.US);
        for (String rawLine : response.split("[\\r\\n]+")) {
            String line = rawLine.replace(" ", "").replace("\t", "").toUpperCase(Locale.US);
            int colon = line.indexOf(':');
            if (colon >= 0) line = line.substring(colon + 1);
            int match = line.indexOf(needle);
            if (match < 0) continue;
            String rest = line.substring(match + needle.length());
            int end = 0;
            while (end < rest.length() && isHex(rest.charAt(end))) end++;
            String hex = rest.substring(0, end);
            if ((hex.length() & 1) != 0) hex = hex.substring(0, hex.length() - 1);
            if (hex.isEmpty()) continue;
            byte[] out = new byte[hex.length() / 2];
            for (int i = 0; i < out.length; i++) {
                try {
                    out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
                } catch (NumberFormatException error) {
                    return null;
                }
            }
            return out;
        }
        return null;
    }

    private static boolean isHex(char c) {
        return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F');
    }

    void close() {
        if (socket != null) {
            try {
                socket.close();
            } catch (IOException ignored) {
            }
        }
        closeQuietly();
    }

    private void closeQuietly() {
        try {
            if (input != null) input.close();
        } catch (IOException ignored) {
        }
        try {
            if (output != null) output.close();
        } catch (IOException ignored) {
        }
        try {
            if (socket != null) socket.close();
        } catch (IOException ignored) {
        }
        input = null;
        output = null;
        socket = null;
    }
}
