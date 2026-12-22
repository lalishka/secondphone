package dev.sweetheart.secondphone;

/** Runs the plain-JVM tests: android-app/test.sh. */
public final class Tests {
    public static void main(String[] args) throws Exception {
        LocalLinkTest.run();
        SafeUrlsTest.run();
        ManifestTest.run();
        SetupExtrasTest.run();
        DisplayTextTest.run();
        GuardTextTest.run();
        SensitiveAppsTest.run();
        OperationLogTest.run();
        BridgeStateTest.run();
        RulesTest.run();
        RelayTest.run();
        UpdateRulesTest.run();
        Ed25519Test.run();
        MainUiTest.run();
        SelectorTest.run();
        ListMergeTest.run();
        IntentPolicyTest.run();
        StillFramesTest.run();
        System.out.println(Check.checks + " checks, " + Check.failures + " failed");
        if (Check.failures > 0) System.exit(1);
    }
}
