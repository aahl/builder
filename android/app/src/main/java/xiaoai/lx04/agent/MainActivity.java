package xiaoai.lx04.agent;

import android.app.Activity;
import android.os.Bundle;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

/** Shows the app's built-in configuration page and starts lx04-agent on launch. */
public class MainActivity extends Activity {
    private ConfigServer server;
    private WebView webView;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        webView = new WebView(this);
        setContentView(webView);
        WebSettings settings = webView.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setAllowFileAccess(false);
        webView.setWebViewClient(new WebViewClient());
        try {
            server = new ConfigServer(this);
            int port = server.start();
            webView.loadUrl("http://127.0.0.1:" + port + "/");
        } catch (Exception error) {
            webView.loadDataWithBaseURL(null,
                    "<html><body style='font-family:sans-serif;padding:24px'><h3>无法启动本地配置页</h3><p>" +
                            error.getMessage() + "</p><p>端口 9997 可能被占用。</p></body></html>",
                    "text/html", "utf-8", null);
        }
        final android.content.Context app = getApplicationContext();
        if (Prefs.autoStart(app)) {
            new Thread(() -> {
                try {
                    AgentController.startAgent(app);
                } catch (Exception ignored) {
                    // The page shows the ADB state; boot/app start is best effort.
                }
            }, "lx04-start").start();
        }
    }

    @Override
    protected void onDestroy() {
        if (server != null) server.stop();
        if (webView != null) {
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }
}
