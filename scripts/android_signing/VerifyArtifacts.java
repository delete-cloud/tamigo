import com.android.apksig.ApkVerifier;
import java.io.File;
import java.io.OutputStream;
import java.security.cert.X509Certificate;
import java.util.jar.JarFile;

class VerifyArtifacts {
    private static void verifyApk(File apk) throws Exception {
        var result = new ApkVerifier.Builder(apk).build().verify();
        var signers = result.getSignerCertificates();
        if (!result.isVerified() || signers.size() != 1) {
            throw new SecurityException("Expected a valid APK with exactly one signer");
        }
        SigningKey.checkSigner(signers.get(0));
    }

    private static void verifyBundle(File bundle) throws Exception {
        // AAB uses JAR signing. A certificate in META-INF alone proves nothing.
        try (var jar = new JarFile(bundle, true)) {
            boolean foundManifest = false;
            var entries = jar.entries();
            while (entries.hasMoreElements()) {
                var entry = entries.nextElement();
                String name = entry.getName();
                if (entry.isDirectory() || name.matches("(?i)META-INF/(MANIFEST\\.MF|[^/]+\\.(SF|RSA|DSA|EC))")) {
                    continue;
                }
                // Reading to EOF makes JarFile verify this entry before exposing its signers.
                try (var input = jar.getInputStream(entry)) {
                    input.transferTo(OutputStream.nullOutputStream());
                }
                var signers = entry.getCodeSigners();
                if (signers == null || signers.length != 1) {
                    throw new SecurityException("Missing or ambiguous AAB entry signature");
                }
                var chain = signers[0].getSignerCertPath().getCertificates();
                SigningKey.checkSigner((X509Certificate) chain.get(0));
                foundManifest |= name.equals("base/manifest/AndroidManifest.xml");
            }
            if (!foundManifest) {
                throw new SecurityException("Missing signed AAB base manifest");
            }
        }
    }

    public static void main(String[] args) throws Exception {
        verifyApk(new File(args[0]));
        verifyBundle(new File(args[1]));
        System.out.println("Verified Tamigo APK and AAB signatures");
    }
}
