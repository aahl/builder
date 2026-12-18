package com.shilapi.xcertplay

import android.os.SystemClock
import android.view.KeyEvent
import com.shilapi.xcertplay.airplay.CarPlayMediaButton
import java.util.Locale

/**
 * When the events of a key DiPlay leaves alone came, for the diagnostic report (#1190). BYD sends a wheel
 * long press as a key of its own. Whether that key comes at the long-press threshold or at the release, and
 * whether it repeats while held, decides whether a seek can follow the driver's finger.
 *
 * The release reads twice: from the key's downTime, as the event is stamped, and from when its press
 * arrived here ([now], uptime). A key that BYD builds itself may carry no downTime, or stamp both events
 * when it sends them; the arrival gap still says when the release came. A tap the car sends as an instant
 * down/up pair reads "released at +0 s, arrived +0 s after the press", the same for every press, so the log
 * still counts such taps as one line. Main thread or one input thread; not synchronized.
 */
internal class KeyHoldTiming<K : Any>(private val now: () -> Long = SystemClock::uptimeMillis) {
    /** [downEventMillis] is null for a press with no downTime. */
    private class Press(val downEventMillis: Long?, val arrivedMillis: Long) {
        var repeats = 0
    }

    private val presses = LinkedHashMap<K, Press>()

    /** A first ACTION_DOWN of [key]. */
    fun pressed(key: K, event: KeyEvent) {
        presses.remove(key)
        presses[key] = Press(sinceDownTime(event), now())
        // A car that never sends a release must not grow this without bound.
        while (presses.size > MAX_KEYS) presses.remove(presses.keys.first())
    }

    /** Any other event of [key]; at the release of a pressed key, the text the report adds to its press. */
    fun after(key: K, event: KeyEvent): String? {
        val press = presses[key] ?: return null
        return when (event.action) {
            KeyEvent.ACTION_DOWN -> {
                press.repeats++
                null
            }
            KeyEvent.ACTION_UP -> {
                presses.remove(key)
                describe(sinceDownTime(event), press.downEventMillis, now() - press.arrivedMillis, press.repeats)
            }
            else -> null
        }
    }

    companion object {
        private const val MAX_KEYS = 16

        private fun sinceDownTime(event: KeyEvent): Long? =
            if (event.downTime <= 0) null else event.eventTime - event.downTime

        /**
         * [upMillis] and [downMillis] are the up and down events' times after the key's downTime, null when it
         * had none; [arrivedMillis] is how long after the press the release arrived.
         */
        internal fun describe(upMillis: Long?, downMillis: Long?, arrivedMillis: Long, repeats: Int): String = buildString {
            if (upMillis == null) append("; released, no downTime") else append("; released at +").append(span(upMillis))
            append(", arrived +").append(span(arrivedMillis)).append(" after the press")
            if (downMillis != null && downMillis >= AT_ONCE_MILLIS) append(", down event at +").append(span(downMillis))
            if (repeats > 0) append(", ").append(repeats).append(if (repeats == 1) " repeat" else " repeats")
        }

        // Coarse on purpose: a press's line must read the same for each tap, or the log loses its count.
        private fun span(millis: Long): String = when {
            millis < AT_ONCE_MILLIS -> "0 s"
            millis < 500 -> "<0.5 s"
            else -> String.format(Locale.US, "%.1f s", millis / 1000.0)
        }

        internal const val AT_ONCE_MILLIS = 50L
    }
}
