package dev.sweetheart.secondphone;

import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.Signature;
import java.util.Arrays;
import java.util.Random;

/** The release approval's signature check: RFC 8032 vectors, then against the JDK's own Ed25519. */
final class Ed25519Test {
    static void run() throws Exception {
        byte[] pub1 = hex("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a");
        byte[] sig1 = hex("e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b");
        Check.that(Ed25519.verify(pub1, new byte[0], sig1), "RFC 8032 test 1");
        byte[] pub2 = hex("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c");
        byte[] sig2 = hex("92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00");
        Check.that(Ed25519.verify(pub2, new byte[] {0x72}, sig2), "RFC 8032 test 2");
        Check.that(!Ed25519.verify(pub2, new byte[] {0x73}, sig2), "another message");
        Check.that(!Ed25519.verify(pub1, new byte[] {0x72}, sig2), "another key");
        // s + L is the same point equation but not canonical: refused.
        byte[] big = sig2.clone();
        java.math.BigInteger l = java.math.BigInteger.ONE.shiftLeft(252).add(new java.math.BigInteger("27742317777372353535851937790883648493"));
        byte[] s = Arrays.copyOfRange(sig2, 32, 64);
        byte[] be = new byte[32];
        for (int i = 0; i < 32; i++) be[i] = s[31 - i];
        byte[] sum = new java.math.BigInteger(1, be).add(l).toByteArray();
        byte[] le = new byte[32];
        for (int i = 0; i < 32 && i < sum.length; i++) le[i] = sum[sum.length - 1 - i];
        System.arraycopy(le, 0, big, 32, 32);
        Check.that(!Ed25519.verify(pub2, new byte[] {0x72}, big), "s >= L refused");
        Check.that(!Ed25519.verify(new byte[31], new byte[0], sig1), "short key");
        Check.that(!Ed25519.verify(pub1, new byte[0], Arrays.copyOf(sig1, 63)), "short signature");
        byte[] notOnCurve = new byte[32];
        Arrays.fill(notOnCurve, (byte) 0xff);
        Check.that(!Ed25519.verify(notOnCurve, new byte[0], sig1), "y >= p refused");

        KeyPairGenerator gen = KeyPairGenerator.getInstance("Ed25519");
        Random rnd = new Random(7);
        int agree = 0;
        for (int i = 0; i < 20; i++) {
            KeyPair kp = gen.generateKeyPair();
            byte[] enc = kp.getPublic().getEncoded();
            byte[] raw = Arrays.copyOfRange(enc, enc.length - 32, enc.length);
            byte[] msg = new byte[rnd.nextInt(300)];
            rnd.nextBytes(msg);
            Signature signer = Signature.getInstance("Ed25519");
            signer.initSign(kp.getPrivate());
            signer.update(msg);
            byte[] sig = signer.sign();
            boolean ok = Ed25519.verify(raw, msg, sig);
            byte[] flipped = sig.clone();
            flipped[rnd.nextInt(64)] ^= (byte) (1 << rnd.nextInt(8));
            if (ok && !Ed25519.verify(raw, msg, flipped)) agree++;
        }
        Check.eq(20, agree, "agrees with the JDK on 20 keys, and refuses one flipped bit");
        Check.that(Ed25519.verify(pub2, "r".getBytes(StandardCharsets.US_ASCII), sig2), "string message");
    }

    private static byte[] hex(String s) {
        byte[] out = new byte[s.length() / 2];
        for (int i = 0; i < out.length; i++) out[i] = (byte) Integer.parseInt(s.substring(2 * i, 2 * i + 2), 16);
        return out;
    }
}
