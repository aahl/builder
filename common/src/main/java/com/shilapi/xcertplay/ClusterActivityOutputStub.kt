package com.shilapi.xcertplay

import android.app.Activity
import android.content.Context
import android.view.Surface
import com.shilapi.xcertplay.airplay.SafeAreaRect
import com.shilapi.xcertplay.hud.ClusterTurnGuidance

/**
 * Temporary LX04 no-op placeholder until the BYD cluster projection feature is removed.
 */
internal object ClusterActivityOutput {
    var mainTaskId: Int = -1
    var surface: Surface? = null

    fun hasConfirmedRoute(): Boolean = false
    fun bind(owner: Any, taskId: Int, callback: (Surface?) -> Unit) {
        mainTaskId = taskId
    }
    fun setStreamActive(active: Boolean) {}
    fun stop(context: Context) {}
    fun stopForSettings() {}
    fun ensure(context: Context) {}
    fun retry(force: Boolean = false) {}
    fun setTurnCard(next: ClusterTurnGuidance?, x: Int, y: Int, size: Int, opacity: Int, night: Boolean) {}
    fun beginSafeAreaPreview(owner: Any, rect: SafeAreaRect, host: Activity? = null) {}
    fun updateSafeAreaPreview(owner: Any, rect: SafeAreaRect) {}
    fun endSafeAreaPreview(owner: Any) {}
}
