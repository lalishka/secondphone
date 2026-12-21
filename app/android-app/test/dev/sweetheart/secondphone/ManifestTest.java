package dev.sweetheart.secondphone;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;

/** F-10: plain HTTP goes only to this phone's own loopback (the tsfunnel link); everything else is TLS. */
final class ManifestTest {
    static void run() throws Exception {
        Path res = Path.of(System.getProperty("droidpod.res.dir"));
        String manifest = Files.readString(res.getParent().resolve("AndroidManifest.xml"), StandardCharsets.UTF_8);
        Check.that(!manifest.contains("usesCleartextTraffic=\"true\""), "no app-wide cleartext");
        Check.that(manifest.contains("android:networkSecurityConfig=\"@xml/network_security_config\""),
                "the manifest names the network security config");
        Path nsc = res.resolve("xml/network_security_config.xml");
        Check.that(Files.exists(nsc), "res/xml/network_security_config.xml exists");
        if (!Files.exists(nsc)) return;
        String xml = Files.readString(nsc, StandardCharsets.UTF_8).replaceAll("<!--[\\s\\S]*?-->", "");
        Check.that(xml.contains("<base-config cleartextTrafficPermitted=\"false\""), "cleartext is off by default");
        String allowed = xml.replaceAll("[\\s\\S]*<domain-config cleartextTrafficPermitted=\"true\">([\\s\\S]*?)</domain-config>[\\s\\S]*", "$1");
        Check.eq("127.0.0.1", allowed.replaceAll("[\\s\\S]*?<domain[^>]*>([^<]+)</domain>[\\s\\S]*?", "$1 ").trim(),
                "only loopback may be reached in cleartext");
    }
}
