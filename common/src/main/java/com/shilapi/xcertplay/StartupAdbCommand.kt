package com.shilapi.xcertplay

import android.content.Context
import android.util.Log
import com.shilapi.xcertplay.adb.AdbKeys
import com.shilapi.xcertplay.adb.LocalAdb
import java.util.concurrent.atomic.AtomicBoolean

/** Runs the optional user-configured command once per process through the local adb shell. */
object StartupAdbCommand {
    private const val TAG = "DiPlayStartupAdb"
    private val started = AtomicBoolean(false)

    fun run(context: Context) {
        val app = context.applicationContext
        val command = AirPlayPersistence.loadStartupAdbCommand(app)
        if (command.isEmpty() || !started.compareAndSet(false, true)) return
        Thread({
            try {
                LocalAdb(AdbKeys.load(app)).use { adb ->
                    val access = adb.connect(mayAsk = false)
                    if (access != LocalAdb.Access.READY) {
                        Log.i(TAG, "Startup command skipped: local ADB $access")
                        return@use
                    }
                    val output = adb.shell(command)
                    if (output == null) Log.w(TAG, "Startup command failed")
                    else Log.i(TAG, "Startup command finished")
                }
            } catch (error: Throwable) {
                Log.w(TAG, "Startup command failed", error)
            }
        }, "diplay-startup-adb").apply { isDaemon = true }.start()
    }
}
