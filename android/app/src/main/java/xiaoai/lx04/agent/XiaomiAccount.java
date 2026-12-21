package xiaoai.lx04.agent;

import android.content.Context;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.UnsupportedEncodingException;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLDecoder;
import java.net.URLEncoder;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** Native Xiaomi account login, OTP verification, device list and optional TTS test. */
final class XiaomiAccount {
    static final String UA = "APP/com.xiaomi.mihome APPV/11.3.203 iosPassportSDK/4.2.50 iOS/26.3.1 MK/aVBob25lMTcsMg== DEVT/aVBob25l DEVS/aU9T BRA/QXBwbGU= L/zh_CN";
    private static final String OTP_UA = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 iOS/26.3.1 MiHome/11.3.203 " + UA;
    private static final String MICOAPI = "micoapi";
    private static final String MIIO_SID = "xiaomiio";
    private static final int MAX_RESPONSE = 4 * 1024 * 1024;
    private static final SecureRandom RANDOM = new SecureRandom();

    interface TokenStore {
        JSONObject load() throws IOException;
        void save(JSONObject tokens) throws IOException;
    }

    interface OtpProvider {
        String provide(String method) throws IOException;
    }

    static final class TokenFileStore implements TokenStore {
        private final Context context;

        TokenFileStore(Context context) {
            this.context = context.getApplicationContext();
        }

        @Override
        public JSONObject load() throws IOException {
            String text = AgentController.readFile(context, AgentController.TOKEN_PATH);
            if (text.trim().isEmpty()) return null;
            try {
                return new JSONObject(text);
            } catch (JSONException error) {
                return null;
            }
        }

        @Override
        public void save(JSONObject tokens) throws IOException {
            if (tokens == null) {
                AgentController.deleteFile(context, AgentController.TOKEN_PATH);
                return;
            }
            try {
                AgentController.writeFile(context, AgentController.TOKEN_PATH, tokens.toString(2) + "\n");
            } catch (JSONException error) {
                throw new IOException("无法编码登录状态");
            }
        }
    }

    static final class LoginError extends Exception {
        final int code;
        final int securityStatus;
        final String verificationUrl;
        final String captchaUrl;

        LoginError(int code, int securityStatus, String verificationUrl, String captchaUrl) {
            super("Xiaomi login rejected (code " + code + ")");
            this.code = code;
            this.securityStatus = securityStatus;
            this.verificationUrl = verificationUrl;
            this.captchaUrl = captchaUrl;
        }
    }

    private static final class LoginResp {
        String qs = "";
        String ssecurity = "";
        int code;
        String passToken = "";
        String description = "";
        int securityStatus;
        long nonce;
        long userId;
        String cUserId = "";
        String result = "";
        String psecurity = "";
        String captchaUrl = "";
        String notificationUrl = "";
        String location = "";
        String serviceParam = "";
        String sign = "";
        String sid = "";
        String callback = "";

        static LoginResp from(JSONObject obj) {
            LoginResp resp = new LoginResp();
            resp.qs = obj.optString("qs", "");
            resp.ssecurity = obj.optString("ssecurity", "");
            resp.code = obj.optInt("code", 0);
            resp.passToken = obj.optString("passToken", "");
            resp.description = obj.optString("description", "");
            resp.securityStatus = obj.optInt("securityStatus", 0);
            resp.nonce = obj.optLong("nonce", 0);
            resp.userId = obj.optLong("userId", 0);
            resp.cUserId = obj.optString("cUserId", "");
            resp.result = obj.optString("result", "");
            resp.psecurity = obj.optString("psecurity", "");
            Object captcha = obj.opt("captchaUrl");
            resp.captchaUrl = captcha == null || captcha == JSONObject.NULL ? "" : String.valueOf(captcha);
            resp.notificationUrl = obj.optString("notificationUrl", "");
            resp.location = obj.optString("location", "");
            resp.serviceParam = obj.optString("serviceParam", "");
            resp.sign = obj.optString("_sign", "");
            resp.sid = obj.optString("sid", "");
            resp.callback = obj.optString("callback", "");
            return resp;
        }
    }

    private static final class OtpResponse {
        Integer code;
        int flag;
        String location = "";
        String finalUrl = "";
    }

    private static final class HttpResponse {
        final int status;
        final String body;
        final String finalUrl;
        final List<String> setCookies;

        HttpResponse(int status, String body, String finalUrl, List<String> setCookies) {
            this.status = status;
            this.body = body;
            this.finalUrl = finalUrl;
            this.setCookies = setCookies;
        }
    }

    private static final class StoredCookie {
        final String name;
        final String value;
        final String domain;
        final String path;

        StoredCookie(String name, String value, String domain, String path) {
            this.name = name;
            this.value = value;
            this.domain = domain;
            this.path = path;
        }
    }

    private static final class CookieJar {
        private final List<StoredCookie> cookies = new ArrayList<>();

        synchronized void store(URL url, List<String> headers) {
            if (headers == null) return;
            String host = url.getHost();
            String defaultPath = defaultPath(url.getPath());
            for (String raw : headers) {
                if (raw == null) continue;
                String[] parts = raw.split(";");
                if (parts.length == 0) continue;
                int eq = parts[0].indexOf('=');
                if (eq <= 0) continue;
                String name = parts[0].substring(0, eq).trim();
                String value = parts[0].substring(eq + 1).trim();
                if (name.isEmpty()) continue;
                String domain = host;
                String path = defaultPath;
                boolean expired = false;
                for (int index = 1; index < parts.length; index++) {
                    String attr = parts[index].trim();
                    int attrEq = attr.indexOf('=');
                    String key = attrEq >= 0 ? attr.substring(0, attrEq).trim().toLowerCase(Locale.ROOT) : attr.toLowerCase(Locale.ROOT);
                    String attrValue = attrEq >= 0 ? attr.substring(attrEq + 1).trim() : "";
                    if (key.equals("domain") && !attrValue.isEmpty()) domain = attrValue;
                    else if (key.equals("path") && !attrValue.isEmpty()) path = attrValue;
                    else if (key.equals("max-age")) {
                        try {
                            if (Long.parseLong(attrValue) <= 0) expired = true;
                        } catch (NumberFormatException ignored) {
                        }
                    }
                }
                remove(name, domain, path);
                if (!expired) cookies.add(new StoredCookie(name, value, domain.toLowerCase(Locale.ROOT), path.isEmpty() ? "/" : path));
            }
        }

        synchronized String header(URL url) {
            String host = url.getHost().toLowerCase(Locale.ROOT);
            String path = url.getPath();
            if (path == null || path.isEmpty()) path = "/";
            StringBuilder out = new StringBuilder();
            for (StoredCookie cookie : cookies) {
                if (!domainMatches(host, cookie.domain) || !pathMatches(path, cookie.path)) continue;
                if (out.length() > 0) out.append("; ");
                out.append(cookie.name).append('=').append(cookie.value);
            }
            return out.toString();
        }

        synchronized String value(String name) {
            for (int index = cookies.size() - 1; index >= 0; index--) {
                StoredCookie cookie = cookies.get(index);
                if (cookie.name.equals(name)) return cookie.value;
            }
            return "";
        }

        private void remove(String name, String domain, String path) {
            String normalizedDomain = domain.toLowerCase(Locale.ROOT);
            cookies.removeIf(cookie -> cookie.name.equals(name) &&
                    cookie.domain.equals(normalizedDomain) && cookie.path.equals(path));
        }

        private static String defaultPath(String path) {
            if (path == null || path.isEmpty() || path.charAt(0) != '/') return "/";
            int slash = path.lastIndexOf('/');
            return slash <= 0 ? "/" : path.substring(0, slash);
        }

        private static boolean domainMatches(String host, String domain) {
            String normalized = domain.startsWith(".") ? domain.substring(1) : domain;
            return host.equals(normalized) || host.endsWith("." + normalized);
        }

        private static boolean pathMatches(String requestPath, String cookiePath) {
            if (cookiePath.equals("/")) return true;
            return requestPath.equals(cookiePath) || requestPath.startsWith(cookiePath.endsWith("/") ? cookiePath : cookiePath + "/");
        }
    }

    private final String username;
    private final String password;
    private final TokenStore tokenStore;
    private final CookieJar jar = new CookieJar();
    private JSONObject tokens;
    private OtpProvider otpProvider;

    XiaomiAccount(String username, String password, TokenStore tokenStore) {
        this.username = username;
        this.password = password;
        this.tokenStore = tokenStore;
    }

    void setOtpProvider(OtpProvider provider) {
        this.otpProvider = provider;
    }

    private boolean hasSid(String sid) {
        return tokens != null && tokens.optJSONObject("sids") != null &&
                tokens.optJSONObject("sids").optJSONObject(sid) != null;
    }

    private void saveTokens() throws IOException {
        if (tokenStore != null) tokenStore.save(tokens);
    }

    void login(String sid) throws IOException, LoginError {
        if (tokens == null && tokenStore != null) {
            JSONObject loaded = tokenStore.load();
            if (loaded != null) {
                if (username.equals(loaded.optString("user_name", ""))) {
                    tokens = loaded;
                } else {
                    tokenStore.save(null);
                }
            }
        }
        if (tokens == null) {
            tokens = new JSONObject();
            try {
                tokens.put("user_name", username);
                tokens.put("device_id", randomString(16).toUpperCase(Locale.ROOT));
                tokens.put("user_id", "");
                tokens.put("pass_token", "");
                tokens.put("sids", new JSONObject());
            } catch (JSONException error) {
                throw new IOException("无法创建登录状态");
            }
        }
        if (!tokens.has("sids") || tokens.optJSONObject("sids") == null) {
            try {
                tokens.put("sids", new JSONObject());
            } catch (JSONException error) {
                throw new IOException("无法创建登录状态");
            }
        }
        List<String> cookies = new ArrayList<>();
        cookies.add("sdkVersion=3.9");
        cookies.add("deviceId=" + tokens.optString("device_id", ""));
        if (!tokens.optString("pass_token", "").isEmpty()) {
            cookies.add("userId=" + tokens.optString("user_id", ""));
            cookies.add("passToken=" + tokens.optString("pass_token", ""));
        }
        LoginResp resp = serviceLogin("serviceLogin?sid=" + urlEncode(sid) + "&_json=true", null, cookies);
        if (resp.code != 0) {
            Map<String, String> data = new LinkedHashMap<>();
            data.put("_json", "true");
            data.put("qs", resp.qs);
            data.put("sid", resp.sid);
            data.put("_sign", resp.sign);
            data.put("callback", resp.callback);
            data.put("user", username);
            data.put("hash", md5Upper(password));
            resp = serviceLogin("serviceLoginAuth2", data, cookies);
            if (resp.code != 0) {
                throw new LoginError(resp.code, resp.securityStatus, resp.notificationUrl, resp.captchaUrl);
            }
        }
        if (!resp.notificationUrl.isEmpty()) {
            if (otpProvider == null) {
                throw new LoginError(resp.code, resp.securityStatus, resp.notificationUrl, resp.captchaUrl);
            }
            resp = verifyOtp(sid, resp.notificationUrl, cookies);
        }
        if (resp.location.isEmpty() || resp.userId == 0 || resp.ssecurity.isEmpty()) {
            throw new IOException("小米登录响应缺少必要凭据");
        }
        try {
            tokens.put("user_id", String.valueOf(resp.userId));
            tokens.put("pass_token", resp.passToken);
        } catch (JSONException error) {
            throw new IOException("无法保存登录状态");
        }
        String serviceToken = securityTokenService(resp.location, resp.ssecurity, resp.nonce);
        try {
            JSONObject sidToken = new JSONObject();
            sidToken.put("ssecurity", resp.ssecurity);
            sidToken.put("service_token", serviceToken);
            tokens.getJSONObject("sids").put(sid, sidToken);
        } catch (JSONException error) {
            throw new IOException("无法保存登录状态");
        }
        saveTokens();
    }

    private LoginResp serviceLogin(String uri, Map<String, String> data, List<String> cookies) throws IOException {
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", UA);
        HttpResponse resp = send(data == null ? "GET" : "POST", "https://account.xiaomi.com/pass/" + uri,
                data, headers, cookies, true, true);
        if (resp.status >= 400) throw new IOException("小米登录请求失败（HTTP " + resp.status + "）");
        String payload = resp.body;
        if (payload.startsWith("&&&START&&&")) payload = payload.substring("&&&START&&&".length());
        try {
            return LoginResp.from(new JSONObject(payload));
        } catch (JSONException error) {
            throw new IOException("小米登录响应无法解析");
        }
    }

    private String securityTokenService(String location, String ssecurity, long nonce) throws IOException {
        String urlText = secureUrl(location, ssecurity, nonce);
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", UA);
        HttpResponse resp = send("GET", urlText, null, headers, null, true, true);
        for (String raw : resp.setCookies) {
            if (raw == null) continue;
            int semicolon = raw.indexOf(';');
            String first = semicolon >= 0 ? raw.substring(0, semicolon) : raw;
            int eq = first.indexOf('=');
            if (eq > 0 && first.substring(0, eq).trim().equals("serviceToken")) {
                return first.substring(eq + 1).trim();
            }
        }
        String fromJar = jar.value("serviceToken");
        if (!fromJar.isEmpty()) return fromJar;
        throw new IOException("小米服务令牌未返回");
    }

    private String secureUrl(String location, String ssecurity, long nonce) throws IOException {
        String nsec = "nonce=" + nonce + "&" + ssecurity;
        try {
            MessageDigest sha1 = MessageDigest.getInstance("SHA-1");
            String clientSign = Base64.encodeToString(sha1.digest(nsec.getBytes(StandardCharsets.UTF_8)), Base64.NO_WRAP);
            return location + "&clientSign=" + urlEncode(clientSign);
        } catch (Exception error) {
            throw new IOException("无法签名小米登录请求");
        }
    }

    private LoginResp verifyOtp(String sid, String notification, List<String> cookies) throws IOException, LoginError {
        String ntf = accountUrl(notification);
        OtpResponse initial = otpRequest(ntf, null, cookies, false);
        String context = queryParam(new URL(ntf), "context");
        Map<String, String> query = new LinkedHashMap<>();
        query.put("sid", sid);
        query.put("supportedMask", "0");
        query.put("_locale", "zh_CN");
        query.put("context", context);
        OtpResponse methods = otpRequest("/identity/list?" + formEncode(query), null, cookies, true);
        int flag = methods.flag;
        String method;
        if (flag == 0) flag = 4;
        if (flag == 8) method = "Email";
        else if (flag == 4) method = "Phone";
        else throw new IOException("不支持的小米安全验证方式");
        otpRequest("/identity/auth/verify" + method + "?_flag=" + flag + "&_json=true", null, cookies, true);
        if (method.equals("Phone")) {
            Map<String, String> ticket = new LinkedHashMap<>();
            ticket.put("retry", "0");
            ticket.put("icode", "");
            ticket.put("_json", "true");
            otpRequest("/identity/auth/sendPhoneTicket", ticket, cookies, true);
        }
        if (otpProvider == null) throw new IOException("缺少验证码输入");
        String code = otpProvider.provide(method).trim();
        if (code.isEmpty()) throw new IOException("验证码不能为空");
        Map<String, String> verify = new LinkedHashMap<>();
        verify.put("_flag", String.valueOf(flag));
        verify.put("ticket", code);
        verify.put("trust", "false");
        verify.put("_json", "true");
        OtpResponse verified = otpRequest("/identity/auth/verify" + method, verify, cookies, true);
        if (verified.location == null || verified.location.isEmpty()) throw new IOException("小米验证未返回继续地址");
        OtpResponse finalStep = otpRequest(verified.location, null, cookies, false);
        URL finalUrl = new URL(finalStep.finalUrl);
        String confirm = queryParam(finalUrl, "confirmUrl");
        if (!confirm.isEmpty()) otpRequest(confirm, null, cookies, false);
        LoginResp resumed = serviceLogin("serviceLogin?sid=" + urlEncode(sid) + "&_json=true", null, cookies);
        if (resumed.code != 0 || !resumed.notificationUrl.isEmpty()) {
            throw new IOException("小米登录未在验证后恢复");
        }
        return resumed;
    }

    private OtpResponse otpRequest(String raw, Map<String, String> form, List<String> cookies, boolean decode) throws IOException {
        String urlText = accountUrl(raw);
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", OTP_UA);
        HttpResponse resp = send(form == null ? "GET" : "POST", urlText, form, headers, cookies, true, true);
        if (resp.status != 200 && decode) throw new IOException("小米验证请求失败（HTTP " + resp.status + "）");
        OtpResponse result = new OtpResponse();
        result.finalUrl = resp.finalUrl;
        if (!decode) return result;
        String payload = resp.body;
        if (payload.startsWith("&&&START&&&")) payload = payload.substring("&&&START&&&".length());
        try {
            JSONObject obj = new JSONObject(payload);
            if (obj.has("code") && !obj.isNull("code")) result.code = obj.optInt("code");
            result.flag = obj.optInt("flag", 0);
            result.location = obj.optString("location", "");
        } catch (JSONException error) {
            throw new IOException("小米验证响应无法解析");
        }
        String path = new URL(urlText).getPath();
        boolean listing = "/identity/list".equals(path) && (result.flag == 4 || result.flag == 8);
        if (result.code != null && result.code != 0 && !listing) {
            throw new IOException("小米验证被拒绝（code " + result.code + "）");
        }
        return result;
    }

    JSONArray deviceList(int master) throws IOException, LoginError {
        String requestId = "app_ios_" + randomString(30);
        String url = "https://api2.mina.mi.com/admin/v2/device_list?master=" + master + "&requestId=" + requestId;
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", UA);
        JSONObject response = request(MICOAPI, "GET", url, null, headers, null, true);
        JSONArray data = response.optJSONArray("data");
        return data != null ? data : new JSONArray();
    }

    void textToSpeech(String deviceId, String text) throws IOException, LoginError {
        String requestId = "app_ios_" + randomString(30);
        JSONObject message = new JSONObject();
        try {
            message.put("text", text);
        } catch (JSONException error) {
            throw new IOException("无法构造播报请求");
        }
        Map<String, String> form = new LinkedHashMap<>();
        form.put("deviceId", deviceId);
        form.put("message", message.toString());
        form.put("method", "text_to_speech");
        form.put("path", "mibrain");
        form.put("requestId", requestId);
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", UA);
        request(MICOAPI, "POST", "https://api2.mina.mi.com/remote/ubus", form, headers, null, true);
    }

    void miotAction(String did, int siid, int aiid, String message) throws IOException, LoginError {
        if (!hasSid(MIIO_SID)) login(MIIO_SID);
        String ssecurity = tokens.optJSONObject("sids").optJSONObject(MIIO_SID).optString("ssecurity", "");
        String dataText = "{\"params\":{\"aiid\":" + aiid + ",\"did\":" + JSONObject.quote(did) +
                ",\"in\":[" + JSONObject.quote(message) + "],\"siid\":" + siid + "}}";
        Map<String, String> form = signData("/miotspec/action", dataText, ssecurity);
        Map<String, String> headers = new HashMap<>();
        headers.put("User-Agent", UA);
        headers.put("x-xiaomi-protocal-flag-cli", "PROTOCAL-HTTP2");
        List<String> extra = new ArrayList<>();
        extra.add("PassportDeviceId=" + tokens.optString("device_id", ""));
        JSONObject response = request(MIIO_SID, "POST", "https://api.io.mi.com/app/miotspec/action",
                form, headers, extra, true);
        JSONObject result = response.optJSONObject("result");
        if (result == null) throw new IOException("测试播报失败");
        int code = result.optInt("code", -1);
        if (code != 0) throw new IOException("测试播报被拒绝（code " + code + "）");
    }

    private JSONObject request(String sid, String method, String url, Map<String, String> form,
                               Map<String, String> headers, List<String> extraCookies, boolean reLogin)
            throws IOException, LoginError {
        if (tokens == null) throw new IOException("尚未登录小米账号");
        if (!hasSid(sid)) login(sid);
        List<String> cookies = new ArrayList<>();
        cookies.add("userId=" + tokens.optString("user_id", ""));
        cookies.add("serviceToken=" + tokens.optJSONObject("sids").optJSONObject(sid).optString("service_token", ""));
        if (extraCookies != null) cookies.addAll(extraCookies);
        HttpResponse resp = send(method, url, form, headers, cookies, false, true);
        JSONObject body = null;
        if (!resp.body.isEmpty()) {
            try {
                body = new JSONObject(resp.body);
            } catch (JSONException error) {
                if (resp.status == 200) throw new IOException("小米接口响应无法解析");
            }
        }
        int code = body != null ? body.optInt("code", 0) : -1;
        String message = body != null ? body.optString("message", "") : "";
        if (resp.status == 200 && body != null && code == 0) return body;
        boolean unauthorized = resp.status == 401 ||
                (resp.status == 200 && message.toLowerCase(Locale.ROOT).contains("auth"));
        if (unauthorized && reLogin) {
            JSONObject sids = tokens.optJSONObject("sids");
            if (sids != null) sids.remove(sid);
            saveTokens();
            login(sid);
            return request(sid, method, url, form, headers, extraCookies, false);
        }
        throw new IOException("小米接口请求失败（HTTP " + resp.status + "，code " + code + "）");
    }

    private Map<String, String> signData(String uri, String dataText, String ssecurity) throws IOException {
        try {
            byte[] ssecurityBytes = Base64.decode(ssecurity, Base64.DEFAULT);
            byte[] nonce = new byte[12];
            byte[] random = new byte[8];
            RANDOM.nextBytes(random);
            System.arraycopy(random, 0, nonce, 0, 8);
            int minutes = (int) (System.currentTimeMillis() / 1000L / 60L);
            ByteBuffer.wrap(nonce, 8, 4).order(ByteOrder.BIG_ENDIAN).putInt(minutes);
            String encodedNonce = Base64.encodeToString(nonce, Base64.NO_WRAP);
            MessageDigest sha256 = MessageDigest.getInstance("SHA-256");
            sha256.update(ssecurityBytes);
            sha256.update(nonce);
            String snonce = Base64.encodeToString(sha256.digest(), Base64.NO_WRAP);
            byte[] snonceBytes = Base64.decode(snonce, Base64.DEFAULT);
            String msg = uri + "&" + snonce + "&" + encodedNonce + "&data=" + dataText;
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(snonceBytes, "HmacSHA256"));
            String signature = Base64.encodeToString(mac.doFinal(msg.getBytes(StandardCharsets.UTF_8)), Base64.NO_WRAP);
            Map<String, String> form = new LinkedHashMap<>();
            form.put("_nonce", encodedNonce);
            form.put("data", dataText);
            form.put("signature", signature);
            return form;
        } catch (Exception error) {
            throw new IOException("无法签名小米接口请求");
        }
    }

    private HttpResponse send(String method, String urlText, Map<String, String> form, Map<String, String> headers,
                              List<String> explicitCookies, boolean useJar, boolean followRedirects) throws IOException {
        String currentUrl = urlText;
        String currentMethod = method;
        Map<String, String> currentForm = form;
        for (int redirects = 0; redirects <= 10; redirects++) {
            URL url = new URL(currentUrl);
            if (!"https".equalsIgnoreCase(url.getProtocol())) throw new IOException("unsupported URL");
            HttpURLConnection connection = (HttpURLConnection) url.openConnection();
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(20_000);
            connection.setReadTimeout(45_000);
            connection.setRequestMethod(currentMethod);
            boolean hasUserAgent = false;
            if (headers != null) {
                for (Map.Entry<String, String> entry : headers.entrySet()) {
                    if ("User-Agent".equalsIgnoreCase(entry.getKey())) hasUserAgent = true;
                    connection.setRequestProperty(entry.getKey(), entry.getValue());
                }
            }
            if (!hasUserAgent) connection.setRequestProperty("User-Agent", UA);
            List<String> cookieParts = new ArrayList<>();
            if (useJar) {
                String jarHeader = jar.header(url);
                if (!jarHeader.isEmpty()) cookieParts.add(jarHeader);
            }
            if (explicitCookies != null) {
                for (String cookie : explicitCookies) {
                    if (cookie != null && !cookie.isEmpty()) cookieParts.add(cookie);
                }
            }
            if (!cookieParts.isEmpty()) connection.setRequestProperty("Cookie", String.join("; ", cookieParts));
            if (!"GET".equals(currentMethod) && currentForm != null) {
                connection.setDoOutput(true);
                connection.setRequestProperty("Content-Type", "application/x-www-form-urlencoded");
                byte[] data = formEncode(currentForm).getBytes(StandardCharsets.UTF_8);
                try (OutputStream out = connection.getOutputStream()) {
                    out.write(data);
                }
            }
            int status = connection.getResponseCode();
            List<String> setCookies = collectSetCookies(connection);
            if (useJar) jar.store(url, setCookies);
            InputStream stream = status >= 400 ? connection.getErrorStream() : connection.getInputStream();
            String body = readAll(stream);
            String location = connection.getHeaderField("Location");
            boolean redirect = status == 301 || status == 302 || status == 303 || status == 307 || status == 308;
            if (followRedirects && redirect && location != null && !location.isEmpty()) {
                if (redirects == 10) throw new IOException("重定向次数过多");
                URL next = new URL(url, location);
                if (status == 303 || ((status == 301 || status == 302) && "POST".equals(currentMethod))) {
                    currentMethod = "GET";
                    currentForm = null;
                }
                currentUrl = next.toString();
                continue;
            }
            return new HttpResponse(status, body, currentUrl, setCookies);
        }
        throw new IOException("重定向次数过多");
    }

    private static List<String> collectSetCookies(HttpURLConnection connection) {
        List<String> result = new ArrayList<>();
        Map<String, List<String>> fields = connection.getHeaderFields();
        if (fields == null) return result;
        for (Map.Entry<String, List<String>> entry : fields.entrySet()) {
            String key = entry.getKey();
            if (key != null && key.equalsIgnoreCase("Set-Cookie") && entry.getValue() != null) {
                result.addAll(entry.getValue());
            }
        }
        return result;
    }

    private static String readAll(InputStream input) throws IOException {
        if (input == null) return "";
        try (InputStream stream = input) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[8192];
            int read;
            while ((read = stream.read(buffer)) >= 0) {
                if (out.size() + read > MAX_RESPONSE) throw new IOException("响应过大");
                out.write(buffer, 0, read);
            }
            return out.toString("UTF-8");
        }
    }

    private static String formEncode(Map<String, String> form) throws IOException {
        StringBuilder out = new StringBuilder();
        for (Map.Entry<String, String> entry : form.entrySet()) {
            if (out.length() > 0) out.append('&');
            out.append(urlEncode(entry.getKey())).append('=').append(urlEncode(entry.getValue() == null ? "" : entry.getValue()));
        }
        return out.toString();
    }

    private static String urlEncode(String value) throws IOException {
        try {
            return URLEncoder.encode(value, "UTF-8");
        } catch (UnsupportedEncodingException error) {
            throw new IOException("无法编码请求");
        }
    }

    private static String accountUrl(String raw) throws IOException {
        try {
            URL base = new URL("https://account.xiaomi.com/");
            URL resolved = new URL(base, raw);
            if (!"https".equalsIgnoreCase(resolved.getProtocol()) ||
                    !"account.xiaomi.com".equalsIgnoreCase(resolved.getHost()) ||
                    resolved.getUserInfo() != null) {
                throw new IOException("invalid Xiaomi verification URL");
            }
            return resolved.toString();
        } catch (IOException error) {
            throw new IOException("invalid Xiaomi verification URL");
        } catch (Exception error) {
            throw new IOException("invalid Xiaomi verification URL");
        }
    }

    private static String queryParam(URL url, String name) {
        String query = url.getQuery();
        if (query == null || query.isEmpty()) return "";
        for (String part : query.split("&")) {
            int eq = part.indexOf('=');
            String key = eq >= 0 ? part.substring(0, eq) : part;
            try {
                if (URLDecoder.decode(key, "UTF-8").equals(name)) {
                    return eq >= 0 ? URLDecoder.decode(part.substring(eq + 1), "UTF-8") : "";
                }
            } catch (Exception ignored) {
            }
        }
        return "";
    }

    private static String md5Upper(String value) throws IOException {
        try {
            MessageDigest md5 = MessageDigest.getInstance("MD5");
            byte[] digest = md5.digest(value.getBytes(StandardCharsets.UTF_8));
            StringBuilder out = new StringBuilder(digest.length * 2);
            for (byte b : digest) out.append(String.format(Locale.ROOT, "%02X", b & 0xff));
            return out.toString();
        } catch (Exception error) {
            throw new IOException("无法处理密码");
        }
    }

    private static String randomString(int length) {
        String charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";
        StringBuilder out = new StringBuilder(length);
        for (int i = 0; i < length; i++) out.append(charset.charAt(RANDOM.nextInt(charset.length())));
        return out.toString();
    }
}
