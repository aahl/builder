package xiaoai.lx04.agent;

import android.app.Activity;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

/** Shows the configuration page hosted by [AgentService]. */
public class MainActivity extends Activity {
    private static final int MAX_LOAD_RETRIES = 10;
    private static final long LOAD_RETRY_MS = 300L;

    private WebView webView;
    private int loadRetries;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        webView = new WebView(this);
        setContentView(webView);
        WebSettings settings = webView.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setAllowFileAccess(false);
        webView.setWebViewClient(new WebViewClient() {
            @Override
            public void onReceivedError(WebView view, int errorCode, String description, String failingUrl) {
                if (loadRetries++ < MAX_LOAD_RETRIES) {
                    new Handler(Looper.getMainLooper()).postDelayed(
                            () -> webView.loadUrl("http://127.0.0.1:" + ConfigServer.PORT + "/"),
                            LOAD_RETRY_MS);
                }
            }
        });
        AgentService.ensureStarted(this);
        loadRetries = 0;
        webView.loadUrl("http://127.0.0.1:" + ConfigServer.PORT + "/");
    }

    @Override
    protected void onDestroy() {
        if (webView != null) {
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }
}
