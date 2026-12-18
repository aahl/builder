package com.shilapi.xcertplay

import android.content.Context

/**
 * Settings lines for the diagnostic report header: call audio, multi-window resolution and the
 * start-up iPhone question.
 * Settings appear under their preference keys, so a report line maps straight to a backup entry.
 * Values after "since app start:" live in memory only: a report saved after a restart shows them reset.
 */
internal object DiagnosticSettingsReport {
    fun lines(context: Context): List<String> = listOf(
        callSettings(context),
        "Multi-window resolution: adapt_pip_resolution=${AirPlayPersistence.loadAdaptPipResolution(context)}",
        StartupPhonePicker.diagnosticLine(DiPlayPreferences.askWhichIphone(context)),
    )

    fun callSettings(context: Context): String =
        "Call settings: call_echo_cancellation=${AirPlayPersistence.loadCallEchoCancellation(context)} " +
            "call_speakerphone=${AirPlayPersistence.loadCallSpeakerphone(context)} " +
            "call_media_output=${AirPlayPersistence.loadCallMediaOutput(context)}"
}
