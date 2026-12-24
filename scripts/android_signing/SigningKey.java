import java.io.ByteArrayInputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.Signature;
import java.security.cert.X509Certificate;
import java.util.Base64;
import java.util.HexFormat;

// Source-file mode in the release prepare job requires only JDK 17.
class SigningKey {
    // SHA-256 of the DER-encoded Tamigo release certificate, independent of Actions secrets.
    private static final String PIN = "DA5D6AB1899E8F0BE84740BF7C079BA88681012115D54A2E6A2982F13C845B48";

    static void checkSigner(X509Certificate cert) throws Exception {
        String digest = HexFormat.of().withUpperCase().formatHex(
                MessageDigest.getInstance("SHA-256").digest(cert.getEncoded()));
        if (!PIN.equals(digest)) {
            throw new SecurityException("Unexpected Android signing certificate");
        }
        cert.checkValidity();
    }

    private static String required(String name) {
        String value = System.getenv(name);
        if (value == null || value.isBlank()) {
            throw new IllegalArgumentException("Missing " + name);
        }
        return value;
    }

    public static void main(String[] args) throws Exception {
        byte[] bytes = Base64.getDecoder().decode(required("ANDROID_KEYSTORE_BASE64"));
        char[] storePassword = required("ANDROID_KEYSTORE_PASSWORD").toCharArray();
        String alias = required("ANDROID_KEY_ALIAS");
        char[] keyPassword = required("ANDROID_KEY_PASSWORD").toCharArray();
        KeyStore store = KeyStore.getInstance("PKCS12");
        store.load(new ByteArrayInputStream(bytes), storePassword);
        if (!(store.getEntry(alias, new KeyStore.PasswordProtection(keyPassword))
                instanceof KeyStore.PrivateKeyEntry entry)) {
            throw new SecurityException("Missing Android private key");
        }
        var cert = (X509Certificate) entry.getCertificate();
        checkSigner(cert);

        // Also prove the private key matches the pinned leaf before starting any builds.
        Signature probe = Signature.getInstance("SHA256withRSA");
        probe.initSign(entry.getPrivateKey());
        probe.update(cert.getEncoded());
        byte[] signature = probe.sign();
        probe.initVerify(cert);
        probe.update(cert.getEncoded());
        if (!probe.verify(signature)) {
            throw new SecurityException("Android private key does not match certificate");
        }
        if (args.length == 1) {
            Files.write(Path.of(args[0]), bytes, StandardOpenOption.CREATE_NEW);
        }
        System.out.println("Verified Tamigo Android release key");
    }
}
