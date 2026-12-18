package com.shilapi.xcertplay.airplay

import java.io.Closeable
import java.net.ProtocolException

/** Incremental framing: a fixed header and at most one exactly sized body. */
internal class ControlMessageReader(
    private val log: (String) -> Unit = {},
) : Closeable {
    private val headerBytes = ByteArray(HEADER_LIMIT + 4)
    private var headerSize = 0
    private var header: RtspMessage.Header? = null
    private var bodyLength = 0
    private var received = 0
    private var body: ByteArray? = null

    fun feed(bytes: ByteArray): List<RtspMessage.Request> {
        val result = ArrayList<RtspMessage.Request>()
        var offset = 0
        try {
            while (offset < bytes.size) {
                if (header == null) {
                    if (headerSize == headerBytes.size) throw ProtocolException("RTSP header over $HEADER_LIMIT bytes")
                    headerBytes[headerSize++] = bytes[offset++]
                    val end = headerSize >= 4 && headerBytes[headerSize - 4] == 13.toByte() &&
                        headerBytes[headerSize - 3] == 10.toByte() && headerBytes[headerSize - 2] == 13.toByte() &&
                        headerBytes[headerSize - 1] == 10.toByte()
                    if (!end) continue
                    if (headerSize - 4 > HEADER_LIMIT) throw ProtocolException("RTSP header over $HEADER_LIMIT bytes")
                    begin(RtspMessage.parseHeader(String(headerBytes, 0, headerSize - 4, Charsets.US_ASCII)))
                }
                val current = header ?: continue
                val count = minOf(bytes.size - offset, bodyLength - received)
                body?.let { bytes.copyInto(it, received, offset, offset + count) }
                received += count
                offset += count
                if (received == bodyLength) {
                    result += RtspMessage.Request(current.method, current.path, current.protocol, current.headers,
                        body ?: ByteArray(0))
                    reset()
                }
            }
            return result
        } catch (error: Throwable) {
            result.forEach { it.close() }
            close()
            throw error
        }
    }

    private fun begin(next: RtspMessage.Header) {
        val length = next.headers["content-length"]?.let {
            val value = it.toIntOrNull()
            if (value == null || value < 0) throw ProtocolException("Invalid Content-Length")
            value
        } ?: 0
        if (length > ORDINARY_BODY_LIMIT) {
            throw ProtocolException("RTSP body of $length bytes over $ORDINARY_BODY_LIMIT")
        }
        body = ByteArray(length)
        header = next
        bodyLength = length
    }

    private fun reset() {
        headerSize = 0
        header = null
        bodyLength = 0
        received = 0
        body = null
    }

    override fun close() {
        reset()
    }

    private companion object {
        private const val HEADER_LIMIT = 16 * 1024
        private const val ORDINARY_BODY_LIMIT = 1024 * 1024
    }
}
