package xiaoai.lx04.agent;

import android.Manifest;
import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

/** Shows the configuration page hosted by [AgentService]. */
public class MainActivity extends Activity {
    static final String EXTRA_REQUEST_LOCATION = "request_location";
    private static final int REQUEST_LOCATION = 1001;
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
        requestLocationIfNeeded(getIntent());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        requestLocationIfNeeded(intent);
    }

    private void requestLocationIfNeeded(Intent intent) {
        if (intent == null || !intent.getBooleanExtra(EXTRA_REQUEST_LOCATION, false)) return;
        if (checkSelfPermission(Manifest.permission.ACCESS_FINE_LOCATION) == PackageManager.PERMISSION_GRANTED
                || checkSelfPermission(Manifest.permission.ACCESS_COARSE_LOCATION) == PackageManager.PERMISSION_GRANTED) {
            return;
        }
        requestPermissions(new String[]{
                Manifest.permission.ACCESS_FINE_LOCATION,
                Manifest.permission.ACCESS_COARSE_LOCATION
        }, REQUEST_LOCATION);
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
