package xiaoai.lx04.agent;

import android.content.Context;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;

/** Runs Xiaomi account login, OTP verification and device matching in the app itself. */
final class SetupManager {
    private static final String TEST_SPEECH = "DeepSeek 接入测试，语音播报连接成功。";

    private final Context context;
    private final Object lock = new Object();
    private boolean running;
    private boolean waitingOtp;
    private String otpCode;
    private String status = "idle";
    private String detail = "";
    private String verificationMethod = "";
    private Integer exactMatches;
    private boolean didConfigured;
    private boolean speechTestSent;

    SetupManager(Context context) {
        this.context = context.getApplicationContext();
    }

    void start(String account, String password, String serial, String mac, boolean useCommand, boolean speak) {
        synchronized (lock) {
            if (running) throw new IllegalStateException("已有登录流程正在运行");
            running = true;
            waitingOtp = false;
            otpCode = null;
            status = "running";
            detail = "";
            verificationMethod = "";
            exactMatches = null;
            didConfigured = false;
            speechTestSent = false;
        }
        new Thread(() -> run(account, password, serial, mac, useCommand, speak), "lx04-xiaomi-setup").start();
    }

    void provideOtp(String code) {
        String trimmed = code.trim();
        if (trimmed.isEmpty()) throw new IllegalArgumentException("验证码不能为空");
        synchronized (lock) {
            if (!running || !waitingOtp) throw new IllegalStateException("当前没有等待验证码的登录流程");
            otpCode = trimmed;
            waitingOtp = false;
            status = "running";
            verificationMethod = "";
            lock.notifyAll();
        }
    }

    JSONObject snapshot() {
        JSONObject out = new JSONObject();
        synchronized (lock) {
            try {
                out.put("status", status);
                if (!detail.isEmpty()) out.put("detail", detail);
                if (!verificationMethod.isEmpty()) out.put("verification_method", verificationMethod);
                if (exactMatches != null) out.put("exact_matches", exactMatches.intValue());
                if (didConfigured) out.put("did_configured", true);
                if (speechTestSent) out.put("speech_test_sent", true);
            } catch (JSONException ignored) {
            }
        }
        return out;
    }

    private String waitForOtp(String method) throws IOException {
        String display = "Phone".equals(method) ? "短信" : ("Email".equals(method) ? "邮箱" : method);
        synchronized (lock) {
            if (!running) throw new IOException("登录流程已取消");
            waitingOtp = true;
            otpCode = null;
            verificationMethod = display;
            status = "verification_required";
        }
        long deadline = System.currentTimeMillis() + 10 * 60 * 1000L;
        synchronized (lock) {
            while (otpCode == null) {
                if (!running) throw new IOException("登录流程已取消");
                long remaining = deadline - System.currentTimeMillis();
                if (remaining <= 0) {
                    waitingOtp = false;
                    throw new IOException("等待验证码超时");
                }
                try {
                    lock.wait(Math.min(remaining, 1000L));
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                    waitingOtp = false;
                    throw new IOException("等待验证码已取消");
                }
            }
            String code = otpCode;
            otpCode = null;
            return code;
        }
    }

    private void run(String accountName, String password, String serial, String mac, boolean useCommand, boolean speak) {
        try {
            XiaomiAccount account = new XiaomiAccount(accountName, password, new XiaomiAccount.TokenFileStore(context));
            account.setOtpProvider(this::waitForOtp);
            account.login("micoapi");
            JSONArray devices = account.deviceList(0);
            int matches = 0;
            JSONObject matched = null;
            for (int index = 0; index < devices.length(); index++) {
                JSONObject device = devices.optJSONObject(index);
                if (device == null) continue;
                if (!"LX04".equals(device.optString("hardware", ""))) continue;
                if (selectorMatches(device, serial, mac)) {
                    matches++;
                    matched = device;
                }
            }
            synchronized (lock) {
                exactMatches = matches;
            }
            if (matches != 1) {
                fail("speaker_match_failed", matches == 0 ? "未找到精确匹配的 LX04" : "匹配到多台 LX04，请同时填写 SN 和 MAC");
                return;
            }
            String miotDid = matched.optString("miotDID", "");
            if (miotDid.isEmpty()) {
                fail("matched_speaker_has_no_miot_did", "");
                return;
            }
            JSONObject cfg = parseObject(AgentController.readFile(context, AgentController.CONFIG_PATH));
            cfg.put("mi_did", miotDid);
            AgentController.writeFile(context, AgentController.CONFIG_PATH, cfg.toString(2) + "\n");
            synchronized (lock) {
                didConfigured = true;
            }
            if (speak) {
                try {
                    if (useCommand) {
                        account.miotAction(miotDid, 5, 3, TEST_SPEECH);
                    } else {
                        account.textToSpeech(matched.optString("deviceID", ""), TEST_SPEECH);
                    }
                } catch (Exception error) {
                    fail("speech_test_failed", safeMessage(error));
                    return;
                }
                synchronized (lock) {
                    speechTestSent = true;
                }
            }
            synchronized (lock) {
                status = "ready";
                running = false;
                waitingOtp = false;
            }
            try {
                AgentController.restartAgent(context);
            } catch (Exception ignored) {
            }
        } catch (XiaomiAccount.LoginError error) {
            fail("xiaomi_login_or_device_list_failed", "小米登录被拒绝（code " + error.code + "）");
        } catch (Exception error) {
            fail("xiaomi_login_or_device_list_failed", safeMessage(error));
        }
    }

    private void fail(String state, String message) {
        synchronized (lock) {
            status = state;
            detail = message == null ? "" : message;
            running = false;
            waitingOtp = false;
            otpCode = null;
            verificationMethod = "";
        }
    }

    private static JSONObject parseObject(String text) throws Exception {
        return text == null || text.trim().isEmpty() ? new JSONObject() : new JSONObject(text);
    }

    private static boolean selectorMatches(JSONObject device, String serial, String mac) {
        String wantedSerial = normalize(serial);
        String wantedMac = normalize(mac);
        if (wantedSerial.isEmpty() && wantedMac.isEmpty()) return false;
        if (!wantedSerial.isEmpty() && !wantedSerial.equals(normalize(device.optString("serialNumber", "")))) return false;
        if (!wantedMac.isEmpty() && !wantedMac.equals(normalize(device.optString("mac", "")))) return false;
        return true;
    }

    private static String normalize(String value) {
        return value == null ? "" : value.replace(":", "").replace("-", "").replace("/", "").replace(" ", "").toUpperCase();
    }

    private static String safeMessage(Throwable error) {
        String message = error == null ? null : error.getMessage();
        if (message == null || message.isEmpty()) return "登录流程失败，请检查网络或账号配置";
        if (message.length() > 300) message = message.substring(0, 300);
        return message;
    }
}
