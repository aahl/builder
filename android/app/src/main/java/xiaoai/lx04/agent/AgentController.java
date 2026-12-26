package xiaoai.lx04.agent;

import android.content.Context;
import android.util.Base64;

import java.io.IOException;
import java.nio.charset.StandardCharsets;

/** Start, restart and inspect lx04-agent through the local root ADB shell. */
final class AgentController {
    static final String APP_DIR = "/data/adb/lx04-deepseek";
    static final String CONFIG_PATH = APP_DIR + "/config.json";
    static final String DEVICE_PATH = APP_DIR + "/device-match.json";
    static final String DNS_PATH = APP_DIR + "/dns-server.txt";
    static final String TOKEN_PATH = APP_DIR + "/.mi.token";

    private static final String STATUS_COMMAND =
            "D=/data/adb/lx04-deepseek; " +
            "if [ -f \"$D/disabled\" ]; then echo disabled; " +
            "elif [ -r \"$D/agent.pid\" ] && [ -d \"/proc/$(cat \"$D/agent.pid\")\" ]; then echo \"running:$(cat \"$D/agent.pid\")\"; " +
            "else echo stopped; fi";

    private static final String START_COMMAND =
            "D=/data/adb/lx04-deepseek; " +
            "if [ ! -x \"$D/run.sh\" ] || [ ! -x \"$D/lx04-agent\" ]; then echo AGENT_FILES_MISSING; " +
            "elif cd \"$D\"; then (setsid /system/bin/sh \"$D/run.sh\" </dev/null >/dev/null 2>&1 &); echo START_REQUESTED; " +
            "else echo START_FAILED; fi";

    private static final String RESTART_COMMAND =
            "D=/data/adb/lx04-deepseek; " +
            "if [ -r \"$D/agent.pid\" ]; then pid=$(cat \"$D/agent.pid\" 2>/dev/null); " +
            "case \"$pid\" in ''|*[!0-9]*) ;; *) kill -TERM \"$pid\" 2>/dev/null || true; " +
            "i=0; while [ -d \"/proc/$pid\" ] && [ $i -lt 3 ]; do sleep 1; i=$((i+1)); done; " +
            "[ -d \"/proc/$pid\" ] && kill -KILL \"$pid\" 2>/dev/null || true ;; esac; fi; " +
            "if [ ! -x \"$D/run.sh\" ] || [ ! -x \"$D/lx04-agent\" ]; then echo AGENT_FILES_MISSING; " +
            "elif cd \"$D\"; then (setsid /system/bin/sh \"$D/run.sh\" </dev/null >/dev/null 2>&1 &); echo START_REQUESTED; " +
            "else echo START_FAILED; fi";

    private AgentController() {}

    static final class Status {
        String adb = "ERROR";
        String agent = "unknown";
        String error = "";
    }

    static Status status(Context context) {
        Status status = new Status();
        LocalAdb adb = new LocalAdb(AdbKeys.load(context));
        try {
            LocalAdb.Access access = adb.connect(false);
            status.adb = access.name();
            if (access != LocalAdb.Access.READY) return status;
            String output = adb.shell(STATUS_COMMAND, LocalAdb.READ_TIMEOUT_MS);
            if (output == null) {
                status.adb = "ERROR";
                status.error = "ADB shell failed";
                return status;
            }
            status.agent = output.isEmpty() ? "unknown" : output;
            return status;
        } catch (Exception error) {
            status.error = String.valueOf(error.getMessage());
            return status;
        } finally {
            adb.close();
        }
    }

    static String authorize(Context context) {
        LocalAdb adb = new LocalAdb(AdbKeys.load(context));
        try {
            return adb.connect(true).name();
        } catch (Exception error) {
            return "ERROR";
        } finally {
            adb.close();
        }
    }

    static String publicKeyLine(Context context) {
        try {
            return AdbKeys.publicKeyLine(AdbKeys.load(context).getPublic());
        } catch (Exception error) {
            return "";
        }
    }

    private static String shell(Context context, String command, int timeoutMillis) throws IOException {
        LocalAdb adb = new LocalAdb(AdbKeys.load(context));
        try {
            LocalAdb.Access access = adb.connect(false);
            if (access != LocalAdb.Access.READY) throw new IOException("ADB " + access);
            String output = adb.shell(command, timeoutMillis);
            if (output == null) throw new IOException("ADB shell failed");
            return output;
        } finally {
            adb.close();
        }
    }

    private static void checkStartOutput(String output, String label) throws IOException {
        if (output.contains("AGENT_FILES_MISSING")) throw new IOException("缺少 lx04-agent 或 run.sh");
        if (!output.contains("START_REQUESTED")) throw new IOException(label + "失败: " + output);
    }

    static void startAgent(Context context) throws IOException {
        checkStartOutput(shell(context, START_COMMAND, 10_000), "启动");
    }

    static String runShellCommand(Context context, String command) throws IOException {
        String output = shell(context, command, 30_000);
        if (output == null) throw new IOException("ADB shell failed");
        return output;
    }

    static void restartAgent(Context context) throws IOException {
        checkStartOutput(shell(context, RESTART_COMMAND, 15_000), "重启");
    }

    static String readFile(Context context, String path) throws IOException {
        String quoted = "'" + path + "'";
        return shell(context, "cat " + quoted + " 2>/dev/null || true", 10_000);
    }

    static void writeFile(Context context, String path, String content) throws IOException {
        String encoded = Base64.encodeToString(content.getBytes(StandardCharsets.UTF_8), Base64.NO_WRAP);
        String quoted = "'" + path + "'";
        String command = "umask 077; mkdir -p " + APP_DIR + "; " +
                "printf '%s' '" + encoded + "' | base64 -d > " + quoted + ".tmp && " +
                "chmod 600 " + quoted + ".tmp && mv -f " + quoted + ".tmp " + quoted + " && echo WRITE_OK";
        String output = shell(context, command, 10_000);
        if (!output.contains("WRITE_OK")) throw new IOException("写入失败: " + output);
    }

    static void deleteFile(Context context, String path) throws IOException {
        shell(context, "rm -f '" + path + "'", 10_000);
    }
}
