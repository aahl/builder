package xiaoai.lx04.agent;

import java.io.BufferedInputStream;
import java.io.Closeable;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.SocketTimeoutException;
import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * A shell on the head unit's own adbd (127.0.0.1:5555). It speaks the plain ADB
 * protocol; the TLS variant used by Android 11+ wireless debugging is not supported.
 * A key is offered for approval only when connect(true) is called explicitly.
 */
final class LocalAdb implements Closeable {
    enum Access { READY, NOT_APPROVED, UNREACHABLE, UNSUPPORTED }

    static final int CONNECT_TIMEOUT_MS = 2_000;
    static final int READ_TIMEOUT_MS = 5_000;
    static final int APPROVAL_TIMEOUT_MS = 60_000;
    static final int APPROVAL_RECHECK_MS = 1_000;
    static final int MAX_COMMAND_TIMEOUT_MS = 30_000;

    private final KeyPair key;
    private final String host;
    private final int port;
    private Socket socket;
    private BufferedInputStream input;
    private OutputStream output;
    private int nextStreamId = 1;
    private final AtomicBoolean cancelled = new AtomicBoolean(false);

    LocalAdb(KeyPair key) {
        this(key, "127.0.0.1", 5555);
    }

    LocalAdb(KeyPair key, String host, int port) {
        this.key = key;
        this.host = host;
        this.port = port;
    }

    synchronized Access connect(boolean mayAsk) {
        if (cancelled.get()) return Access.UNREACHABLE;
        if (socket != null && !socket.isClosed()) return Access.READY;
        try {
            Socket opened = new Socket();
            socket = opened;
            if (cancelled.get()) throw new IOException("ADB operation cancelled");
            opened.connect(new InetSocketAddress(host, port), CONNECT_TIMEOUT_MS);
            opened.setSoTimeout(READ_TIMEOUT_MS);
            opened.setTcpNoDelay(true);
            input = new BufferedInputStream(opened.getInputStream());
            output = opened.getOutputStream();
            send(new AdbPacket(AdbPacket.CNXN, AdbPacket.VERSION, AdbPacket.MAX_PAYLOAD,
                    "host::\u0000".getBytes(StandardCharsets.UTF_8)));
            Access access = handshake(mayAsk);
            if (access != Access.READY) closeQuietly();
            return access;
        } catch (SocketTimeoutException error) {
            closeQuietly();
            return mayAsk ? Access.NOT_APPROVED : Access.UNREACHABLE;
        } catch (IOException error) {
            closeQuietly();
            return Access.UNREACHABLE;
        }
    }

    synchronized String shell(String command) {
        return shell(command, READ_TIMEOUT_MS);
    }

    synchronized String shell(String command, int readTimeoutMillis) {
        if (cancelled.get()) return null;
        if (socket == null || socket.isClosed()) {
            if (connect(false) != Access.READY) return null;
        }
        if (readTimeoutMillis < 1 || readTimeoutMillis > MAX_COMMAND_TIMEOUT_MS) {
            throw new IllegalArgumentException("timeout");
        }
        try {
            socket.setSoTimeout(readTimeoutMillis);
            int local = nextStreamId++;
            send(new AdbPacket(AdbPacket.OPEN, local, 0,
                    ("shell:" + command + "\u0000").getBytes(StandardCharsets.UTF_8)));
            int remote = 0;
            boolean finished = false;
            StringBuilder text = new StringBuilder();
            while (!finished) {
                AdbPacket packet = receive();
                if (packet.command == AdbPacket.OKAY && packet.arg1 == local) {
                    remote = packet.arg0;
                } else if (packet.command == AdbPacket.WRTE && packet.arg1 == local) {
                    text.append(new String(packet.payload, StandardCharsets.UTF_8));
                    send(new AdbPacket(AdbPacket.OKAY, local, packet.arg0, new byte[0]));
                } else if (packet.command == AdbPacket.CLSE && packet.arg1 == local) {
                    if (remote != 0) send(new AdbPacket(AdbPacket.CLSE, local, remote, new byte[0]));
                    finished = true;
                } else if (packet.command == AdbPacket.WRTE) {
                    send(new AdbPacket(AdbPacket.CLSE, packet.arg1, packet.arg0, new byte[0]));
                }
            }
            String result = text.toString().trim();
            socket.setSoTimeout(READ_TIMEOUT_MS);
            return result;
        } catch (IOException error) {
            closeQuietly();
            return null;
        }
    }

    @Override
    public synchronized void close() {
        closeQuietly();
    }

    private Access handshake(boolean mayAsk) throws IOException {
        AdbPacket packet = receive();
        if (packet.command == AdbPacket.STLS) return Access.UNSUPPORTED;
        if (packet.command == AdbPacket.CNXN) return Access.READY;
        if (packet.command != AdbPacket.AUTH || packet.arg0 != AdbPacket.AUTH_TOKEN) return Access.UNREACHABLE;
        send(new AdbPacket(AdbPacket.AUTH, AdbPacket.AUTH_SIGNATURE, 0,
                AdbKeys.sign(packet.payload, key.getPrivate())));
        packet = receive();
        if (packet.command == AdbPacket.CNXN) return Access.READY;
        if (!mayAsk) return Access.NOT_APPROVED;
        send(new AdbPacket(AdbPacket.AUTH, AdbPacket.AUTH_PUBLIC_KEY, 0,
                AdbKeys.publicKeyMessage(key.getPublic())));
        return awaitApproval();
    }

    private Access awaitApproval() throws IOException {
        BufferedInputStream pendingInput = input;
        if (pendingInput == null) throw new IOException("not connected");
        long deadline = System.nanoTime() + APPROVAL_TIMEOUT_MS * 1_000_000L;
        socket.setSoTimeout(APPROVAL_RECHECK_MS);
        try {
            while (System.nanoTime() < deadline) {
                pendingInput.mark(AdbPacket.MAX_PAYLOAD + 24);
                try {
                    AdbPacket packet = receive();
                    return packet.command == AdbPacket.CNXN ? Access.READY : Access.NOT_APPROVED;
                } catch (SocketTimeoutException timeout) {
                    pendingInput.reset();
                    LocalAdb probe = new LocalAdb(key, host, port);
                    try {
                        if (probe.connect(false) == Access.READY) {
                            closeQuietly();
                            return connect(false);
                        }
                    } finally {
                        probe.close();
                    }
                }
            }
            return Access.NOT_APPROVED;
        } finally {
            if (socket != null && !socket.isClosed()) socket.setSoTimeout(READ_TIMEOUT_MS);
        }
    }

    private void send(AdbPacket packet) throws IOException {
        OutputStream out = output;
        if (out == null) throw new IOException("not connected");
        out.write(packet.encode());
        out.flush();
    }

    private AdbPacket receive() throws IOException {
        InputStream in = input;
        if (in == null) throw new IOException("not connected");
        return AdbPacket.read(in);
    }

    private void closeQuietly() {
        try {
            if (socket != null) socket.close();
        } catch (IOException ignored) {
        }
        socket = null;
        input = null;
        output = null;
        nextStreamId = 1;
    }
}
