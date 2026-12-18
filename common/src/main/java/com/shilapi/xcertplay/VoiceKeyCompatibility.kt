package com.shilapi.xcertplay

import android.content.Context
import android.media.AudioManager
import com.shilapi.xcertplay.hud.BydNavigationOutputs

/** True while a CarPlay call is active or Android is in a call audio mode. */
internal fun inCall(context: Context): Boolean =
    BydNavigationOutputs.carPlayCall() != null ||
        (context.getSystemService(Context.AUDIO_SERVICE) as? AudioManager)?.mode.let {
            it != null && it != AudioManager.MODE_NORMAL
        }

/** De-duplicates the same steering-wheel voice key arriving through two routes. */
class VoiceKeyPair {
    private var carPlayKeyMillis: Long? = null
    private var genericKeyMillis: Long? = null

    fun allowCarPlayKey(nowMillis: Long): Boolean = take(nowMillis, genericKeyMillis) { carPlayKeyMillis = it }
    fun allowGenericKey(nowMillis: Long): Boolean = take(nowMillis, carPlayKeyMillis) { genericKeyMillis = it }

    private fun take(now: Long, other: Long?, record: (Long) -> Unit): Boolean {
        if (other != null && now - other in 0 until WINDOW_MILLIS) return false
        record(now)
        return true
    }

    companion object {
        const val WINDOW_MILLIS = 1_500L

        val shared = VoiceKeyPair()
    }
}
