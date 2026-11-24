// Modified or added for XiaoSeek LX04 Web Setup. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
// Plays one audio file through the Android audio framework. It runs under
// app_process, which lands in the mediaserver SELinux domain on this firmware:
// the file must be opened here and passed as a descriptor, because that domain
// cannot read /data/adb or /data/local/tmp paths on its own.
package com.lx04;

import android.media.MediaPlayer;

import java.io.File;
import java.io.FileInputStream;

public final class Say {
    public static void main(String[] args) {
        if (args.length < 1) {
            System.err.println("usage: Say <audio-file>");
            System.exit(2);
        }
        FileInputStream in = null;
        MediaPlayer player = new MediaPlayer();
        try {
            in = new FileInputStream(new File(args[0]));
            player.setDataSource(in.getFD());
            player.prepare();
            int duration = player.getDuration();
            System.out.println("playing " + args[0] + " duration=" + duration + "ms");
            player.start();
            long deadline = System.currentTimeMillis() + duration + 5000L;
            while (player.isPlaying() && System.currentTimeMillis() < deadline) {
                Thread.sleep(50L);
            }
            System.out.println("done");
        } catch (Exception e) {
            System.err.println("play failed: " + e);
            System.exit(3);
        } finally {
            player.release();
            if (in != null) {
                try {
                    in.close();
                } catch (Exception ignored) {
                }
            }
        }
    }
}
