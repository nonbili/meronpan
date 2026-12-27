package jp.nonbili.meronpan;

import android.content.Context;
import android.util.Log;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;

/** The fastText language detection model shipped in the APK. */
public final class BundledModel {
    private static final String TAG = "BundledModel";

    private BundledModel() {}

    /** Copies lid.176.ftz from the assets to app storage, where native fastText can open it. */
    public static synchronized void extract(Context context) {
        File dir = new File(context.getFilesDir(), "meronpan/bergamot/runtime");
        File dst = new File(dir, "lid.176.ftz");
        if (dst.exists() && dst.length() > 0) {
            return;
        }
        try (InputStream in = context.getAssets().open("bergamot-runtime/lid.176.ftz")) {
            if (!dir.exists() && !dir.mkdirs()) {
                return;
            }
            File tmp = new File(dir, "lid.176.ftz.tmp");
            try (OutputStream out = new FileOutputStream(tmp)) {
                byte[] buf = new byte[64 * 1024];
                int n;
                while ((n = in.read(buf)) > 0) {
                    out.write(buf, 0, n);
                }
            }
            if (!tmp.renameTo(dst)) {
                tmp.delete();
            }
        } catch (Exception e) {
            Log.w(TAG, "extract failed", e);
        }
    }
}
