package jp.nonbili.meronpan;

import android.app.Service;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.os.IBinder;

import java.nio.charset.StandardCharsets;

/**
 * Lets other apps, such as Meron, translate with Meronpan's on-device engine
 * without opening Meronpan. The engine is shared with the UI when both run.
 */
public class TranslationService extends Service {
    static {
        System.loadLibrary("wails");
    }

    // Implemented in companion_android.go. UTF-8 bytes, as JNI strings mangle emoji.
    private static native byte[] nativeCall(byte[] filesDir, byte[] method, byte[] payload, boolean metered);

    private static native void nativeCancelAll();

    private final ITranslationService.Stub binder = new ITranslationService.Stub() {
        @Override
        public String call(String method, String payload) {
            BundledModel.extract(TranslationService.this);
            return new String(
                    nativeCall(utf8(getFilesDir().getAbsolutePath()), utf8(method), utf8(payload), onMeteredNetwork()),
                    StandardCharsets.UTF_8);
        }
    };

    @SuppressWarnings("deprecation") // getActiveNetworkInfo: its replacement needs API 23.
    private boolean onMeteredNetwork() {
        ConnectivityManager connectivity = (ConnectivityManager) getSystemService(CONNECTIVITY_SERVICE);
        // Android calls having no network metered; the download reports that better.
        return connectivity.getActiveNetworkInfo() != null && connectivity.isActiveNetworkMetered();
    }

    private static byte[] utf8(String value) {
        return (value == null ? "" : value).getBytes(StandardCharsets.UTF_8);
    }

    @Override
    public IBinder onBind(Intent intent) {
        return binder;
    }

    @Override
    public void onDestroy() {
        // The last client is gone, so nobody is waiting for what still runs.
        nativeCancelAll();
        super.onDestroy();
    }
}
