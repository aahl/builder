package com.shilapi.xcertplay

import android.app.Application

/** Runs process-scoped startup work once on each cold start of DiPlay. */
class DiPlayApplication : Application() {
    override fun onCreate() {
        super.onCreate()
        StartupAdbCommand.run(this)
    }
}
