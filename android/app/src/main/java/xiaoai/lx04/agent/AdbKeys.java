package xiaoai.lx04.agent;

import android.content.Context;
import android.util.Base64;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.PrivateKey;
import java.security.PublicKey;
import java.security.Signature;
import java.security.interfaces.RSAPublicKey;
import java.security.spec.PKCS8EncodedKeySpec;
import java.security.spec.X509EncodedKeySpec;

/** The app's own ADB key; adbd remembers it after the key is trusted once. */
final class AdbKeys {
    private static final int KEY_BITS = 2048;
    private static final String NAME = " xiaoai.lx04.agent";
    private static final byte[] SHA1_DIGEST_INFO = new byte[] {
            0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x0e, 0x03, 0x02, 0x1a, 0x05, 0x00, 0x04, 0x14,
    };

    private AdbKeys() {}

    static synchronized KeyPair load(Context context) {
        File dir = new File(context.getNoBackupFilesDir(), "adb");
        File privateFile = new File(dir, "adbkey.private");
        File publicFile = new File(dir, "adbkey.public");
        try {
            if (privateFile.isFile() && publicFile.isFile()) {
                KeyFactory factory = KeyFactory.getInstance("RSA");
                return new KeyPair(
                        factory.generatePublic(new X509EncodedKeySpec(readFile(publicFile))),
                        factory.generatePrivate(new PKCS8EncodedKeySpec(readFile(privateFile))));
            }
        } catch (Exception ignored) {
            // Regenerate if the stored files are missing or broken.
        }
        try {
            KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
            generator.initialize(KEY_BITS);
            KeyPair pair = generator.generateKeyPair();
            dir.mkdirs();
            writeFile(privateFile, pair.getPrivate().getEncoded());
            writeFile(publicFile, pair.getPublic().getEncoded());
            return pair;
        } catch (Exception error) {
            throw new RuntimeException("Could not create ADB key", error);
        }
    }

    static byte[] sign(byte[] token, PrivateKey key) throws IOException {
        try {
            Signature signature = Signature.getInstance("NONEwithRSA");
            signature.initSign(key);
            signature.update(SHA1_DIGEST_INFO);
            signature.update(token);
            return signature.sign();
        } catch (GeneralSecurityException error) {
            throw new IOException("Could not sign ADB token", error);
        }
    }

    /** The public key in adbd's stored android_pubkey format, without the trailing name/NUL. */
    private static byte[] publicKeyBlob(PublicKey publicKey) {
        RSAPublicKey rsa = (RSAPublicKey) publicKey;
        BigInteger n = rsa.getModulus();
        int words = KEY_BITS / 32;
        BigInteger r32 = BigInteger.ONE.shiftLeft(32);
        BigInteger n0inv = r32.subtract(n.mod(r32).modInverse(r32));
        BigInteger rr = BigInteger.ONE.shiftLeft(2 * KEY_BITS).mod(n);
        ByteBuffer blob = ByteBuffer.allocate(8 + 2 * KEY_BITS / 8 + 4).order(ByteOrder.LITTLE_ENDIAN);
        blob.putInt(words);
        blob.putInt(n0inv.intValue());
        blob.put(littleEndian(n, KEY_BITS / 8));
        blob.put(littleEndian(rr, KEY_BITS / 8));
        blob.putInt(rsa.getPublicExponent().intValue());
        return blob.array();
    }

    static byte[] publicKeyMessage(PublicKey publicKey) {
        String text = Base64.encodeToString(publicKeyBlob(publicKey), Base64.NO_WRAP) + NAME + "\u0000";
        return text.getBytes(StandardCharsets.UTF_8);
    }

    static String publicKeyLine(PublicKey publicKey) {
        return Base64.encodeToString(publicKeyBlob(publicKey), Base64.NO_WRAP) + NAME;
    }

    private static byte[] littleEndian(BigInteger value, int size) {
        byte[] bigEndian = value.toByteArray();
        byte[] out = new byte[size];
        for (int index = 0; index < size; index++) {
            int source = bigEndian.length - 1 - index;
            out[index] = source >= 0 ? bigEndian[source] : 0;
        }
        return out;
    }

    private static byte[] readFile(File file) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        try (FileInputStream input = new FileInputStream(file)) {
            byte[] buffer = new byte[4096];
            int read;
            while ((read = input.read(buffer)) >= 0) out.write(buffer, 0, read);
        }
        return out.toByteArray();
    }

    private static void writeFile(File file, byte[] data) throws IOException {
        try (FileOutputStream output = new FileOutputStream(file)) {
            output.write(data);
        }
    }
}
