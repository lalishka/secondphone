package dev.sweetheart.secondphone;

import android.app.Application;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.util.Log;
import java.util.Arrays;

public final class DroidPodApplication extends Application {
    // Only Prefs accesses the window, under its lock. Never restore it from disk.
    String pairingCode = "";
    long pairingExpiresAt;

    @Override
    protected void attachBaseContext(Context base) {
        super.attachBaseContext(base);
        CrashNote.watch(this);
        // It has to see whether anything was saved before this version ran. Android opens the providers before
        // onCreate, and setup's first call to one (UpdateProvider) saves a setting on a phone that is new.
        initializeConnections(getSharedPreferences(Prefs.PREFS, MODE_PRIVATE), neverUpdated());
    }

    @Override
    public void onCreate() {
        super.onCreate();
        // Run before any service, even when Android starts us without an activity.
        initializePreferences(getSharedPreferences(Prefs.PREFS, MODE_PRIVATE));
        BridgeService.clearPausedNotice(this);
    }

    /** Whether this very install is the first one: Android keeps both times, and an update moves only the second. */
    private boolean neverUpdated() {
        try {
            PackageInfo own = getPackageManager().getPackageInfo(getPackageName(), 0);
            return own.firstInstallTime > 0 && own.firstInstallTime == own.lastUpdateTime;
        } catch (PackageManager.NameNotFoundException e) {
            return false;
        }
    }

    /**
     * AIs connect other AIs (Prefs.KEY_AGENT_CONNECTIONS), decided once: on for a new install, whose first
     * approval and setup say so. A phone that updated from a version without it stays off, and its owner is
     * asked on Home. Only a fresh install opens our own screen too. Keep this marker from older builds:
     * updates must preserve even an implicit off. No window exists yet and MainActivity masks before display.
     */
    static void initializeConnections(SharedPreferences prefs, boolean neverUpdated) {
        String marker = "agent_connections_default_v1";
        if (prefs.getBoolean(marker, false)) return;
        SharedPreferences.Editor editor = prefs.edit().putBoolean(marker, true);
        // A value that is there was set by the owner, over the cable or on Home.
        if (neverUpdated && prefs.getAll().isEmpty()) {
            editor.putBoolean(Prefs.KEY_AGENT_CONNECTIONS, true);
            editor.putBoolean(Prefs.KEY_OWN_SCREEN, true);
        } else if (!prefs.contains(Prefs.KEY_AGENT_CONNECTIONS)) {
            editor.putBoolean(Prefs.KEY_CONNECTIONS_OFFER, true);
        }
        // Not saved: this run goes by what was decided, and the next start decides again.
        if (!editor.commit()) Log.w("SecondPhone", "Could not persist the connections default");
    }

    static void initializePreferences(SharedPreferences prefs) {
        initializeGuard(prefs);
        SharedPreferences.Editor update = prefs.edit().remove(Prefs.KEY_PAIRING_CODE);
        if (prefs.getBoolean(Prefs.KEY_LEGACY_NETWORK, false)) {
            // Retiring a private transport must not publish its server without owner action.
            update.remove(Prefs.KEY_LEGACY_NETWORK).putBoolean(Prefs.KEY_PAUSED, true);
        }
        update.apply();
    }

    /**
     * Payment, banking, card, securities, identity and crypto apps that
     * phone_intent refused in code until 0.4.6. They move to the visible
     * protected list once, on a new install and on update alike, so nothing
     * the code blocked opens by itself; the owner unticks any of them there.
     * Frozen snapshot: never add packages here.
     */
    static final java.util.List<String> PAYMENT_DEFAULTS = Arrays.asList(
            "viva.republica.toss", "com.kakaopay.*", "com.kakaobank.*", "com.kbstar.*", "com.kbcard.*",
            "com.shinhan.*", "com.shcard.*", "com.wooribank.*", "com.wooricard.*", "com.kebhana.*",
            "com.hanaskcard.*", "nh.smart.*", "com.nh.*", "com.ibk.*", "com.epost.*", "com.sc.danb.*",
            "com.kbankwith.*", "com.samsungcard.*", "kr.co.samsungcard.*", "com.hyundaicard.*",
            "com.lcacApp.*", "com.lottecard.*", "com.bccard.*", "com.naverfin.payapp",
            "com.samsung.android.spay", "com.samsung.android.samsungpay.*",
            "com.google.android.apps.walletnfcrel", "com.paypal.*", "com.tmoney.*",
            "com.sktelecom.tauth", "com.kt.ktauth", "com.lguplus.smartotp", "com.dunamu.*", "com.btckorea.*",
            "io.metamask", "com.wallet.crypto.trustapp",
            "com.hanabank.*", "com.nonghyup.*", "com.shinhaninvest.*", "com.miraeasset.*", "com.kiwoom.*",
            "com.truefriend.*", "com.samsungpop.*", "com.nhnent.payapp", "com.ssg.serviceapp.*", "kr.go.mobileid",
            "kr.go.minwon.*", "com.samsung.android.spayfw", "com.samsung.android.dkey", "com.coinone.*", "com.korbit.*",
            "com.binance.*", "com.google.android.apps.authenticator2");

    static void initializeGuard(SharedPreferences prefs) {
        initializeOwnerRules(prefs);
        String marker = "guard_payment_v2";
        if (prefs.getBoolean(marker, false)) return;
        // The owner's own choices stay: their exceptions (!package) are respected.
        String saved = prefs.getString(Prefs.KEY_GUARD_APPS, "");
        SharedPreferences.Editor editor = prefs.edit()
                .putString(Prefs.KEY_GUARD_APPS, SensitiveApps.migrate(saved, PAYMENT_DEFAULTS));
        if (!editor.putBoolean(marker, true).commit()) {
            Log.w("SecondPhone", "Could not persist protected app migration");
        }
    }

    private static void initializeOwnerRules(SharedPreferences prefs) {
        String marker = "guard_owner_rules_v1";
        if (prefs.getBoolean(marker, false)) return;
        SharedPreferences.Editor editor = prefs.edit();
        // A fresh install has no SecondPhone settings yet. Mark it before setup writes any.
        if (!prefs.getAll().isEmpty()) {
            String saved = prefs.getString(Prefs.KEY_GUARD_APPS, "");
            editor.putString(Prefs.KEY_GUARD_APPS, SensitiveApps.migrate(saved, Arrays.asList(
                    // Frozen pre-migration snapshot. Never add packages here.
                    "com.x8bit.bitwarden",
                    "com.onepassword.android",
                    "com.agilebits.onepassword",
                    "com.lastpass.lpandroid",
                    "com.dashlane",
                    "keepass2android.*",
                    "com.kunzisoft.keepass.*",
                    "proton.android.pass",
                    "com.google.android.apps.authenticator2",
                    "com.authy.authy",
                    "com.azure.authenticator",
                    "com.duosecurity.duomobile",
                    "com.beemdevelopment.aegis",
                    "org.fedorahosted.freeotp",
                    "com.yubico.yubioath",
                    "com.bitwarden.authenticator",
                    "com.twofasapp",
                    "com.okta.android.auth",
                    "com.google.android.apps.walletnfcrel",
                    "com.samsung.android.spay",
                    "com.paypal.android.p2pmobile",
                    "com.venmo",
                    "com.squareup.cash",
                    "com.revolut.revolut",
                    "com.transferwise.android",
                    "com.kakaopay.app",
                    "com.coinbase.android",
                    "io.metamask",
                    "com.wallet.crypto.trustapp",
                    "com.binance.dev",
                    "viva.republica.toss",
                    "com.kakaobank.channel",
                    "com.kbankwith.smartbank",
                    "com.kbstar.*",
                    "com.kbcard.*",
                    "com.shinhan.*",
                    "com.wooribank.*",
                    "com.hanabank.*",
                    "com.ibk.*",
                    "nh.smart.*",
                    "com.chase.*",
                    "com.wf.wellsfargomobile",
                    "com.infonow.bofa",
                    "com.citi.citimobile",
                    "com.eg.android.AlipayGphone",
                    "com.unionpay",
                    "com.chinatelecom.bestpayclient",
                    "com.jd.jrapp",
                    "com.huawei.wallet",
                    "com.icbc",
                    "com.chinamworld.main",
                    "com.android.bankabc",
                    "com.chinamworld.bocmbci",
                    "com.cmbchina.ccd.pluto.cmbActivity",
                    "cmb.pb",
                    "com.bankcomm.Bankcomm",
                    "com.yitong.mbank.psbc",
                    "cn.com.spdb.mobilebank.per",
                    "com.cib.cibmb",
                    "cn.com.cmbc.newmbank",
                    "com.cebbank.mobile.cemb",
                    "com.pingan.paces.ccms"
            )));
        }
        if (!editor.putBoolean(marker, true).commit()) {
            Log.w("SecondPhone", "Could not persist protected app migration");
        }
    }
}
