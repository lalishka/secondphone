package dev.sweetheart.secondphone;

import static dev.sweetheart.secondphone.MainUi.DONE;
import static dev.sweetheart.secondphone.MainUi.TAB_HOME;
import static dev.sweetheart.secondphone.MainUi.TAB_SETTINGS;
import static dev.sweetheart.secondphone.MainUi.TODO;

import android.Manifest;
import android.annotation.TargetApi;
import android.app.Activity;
import android.app.AlertDialog;
import android.app.NotificationManager;
import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Rect;
import android.graphics.Typeface;
import android.graphics.drawable.BitmapDrawable;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.InsetDrawable;
import android.graphics.drawable.RippleDrawable;
import android.media.projection.MediaProjectionManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.PersistableBundle;
import android.os.PowerManager;
import android.os.SystemClock;
import android.provider.Settings;
import android.text.Editable;
import android.text.InputType;
import android.text.TextUtils;
import android.text.TextWatcher;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.window.OnBackInvokedCallback;
import android.window.OnBackInvokedDispatcher;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.function.Consumer;

public class MainActivity extends Activity {
    // Resolved for this Activity's configuration. A system theme change recreates it.
    private int ground, surface, dividerColor, controlColor, outline, ink, secondary, hintColor;
    private int accent, primaryFill, activeFill, caution, cautionFill, cautionBorder, danger, offlineFill;

    private void readPalette() {
        ground = getColor(R.color.ground);
        surface = getColor(R.color.surface);
        dividerColor = getColor(R.color.divider);
        controlColor = getColor(R.color.control);
        outline = getColor(R.color.outline);
        ink = getColor(R.color.ink);
        secondary = getColor(R.color.secondary);
        hintColor = getColor(R.color.hint);
        accent = getColor(R.color.accent);
        primaryFill = getColor(R.color.primary);
        activeFill = getColor(R.color.active);
        caution = getColor(R.color.caution);
        cautionFill = getColor(R.color.caution_surface);
        cautionBorder = getColor(R.color.caution_border);
        danger = getColor(R.color.danger);
        offlineFill = getColor(R.color.offline_surface);
    }

    /** Caps content width on tablets and landscape screens so cards and labels stay balanced. */
    private static final int MAX_CONTENT_DP = 600;

    private static final int REQ_NOTIFICATIONS = 1001;
    private static final int REQ_LEGACY_SCREENSHOT = 1002;

    private final Handler handler = new Handler(Looper.getMainLooper());
    private int refreshTick;
    private final Runnable refresher = new Runnable() {
        @Override
        public void run() {
            // The client count lives in tsfunnel; ask for it every few seconds.
            if (refreshTick++ % 3 == 0) ControlClient.pollControl(MainActivity.this);
            updateUi();
            showPhoneApproval();
            handler.postDelayed(this, 1000);
        }
    };

    private int activeTab = TAB_HOME;
    private boolean checksExpanded = false;
    private int manualSetupStep = -1;
    private OnBackInvokedCallback backCallback;
    private boolean backCallbackRegistered = false;

    // Navigation & top-level containers
    private ScrollView scroll;
    private LinearLayout contentColumn;
    private int keyboardHeight;
    private View homeHeader;
    private View settingsHeader;
    private LinearLayout setupContainer;
    private LinearLayout homeContainer;
    private LinearLayout settingsContainer;

    // First-run Setup views
    private TextView setupProgressText;
    private View setupRestrictedBox;
    private SetupStep[] setupSteps;
    private TextView tailnetSwitchHint;
    private TextView setupSkipLink;

    // Home views
    private LinearLayout statusBanner;
    private ImageView statusSymbol;
    private MainUi.Status shownStatus;
    private ProgressBar statusSpinner;
    private TextView statusTitle;
    private TextView statusDetail;
    private Button statusActionBtn;
    private LinearLayout warningBanner;
    private TextView warningText;
    private Button warningActionBtn;
    private LinearLayout warningChecksList;
    private String lastMissingChecksSignature = "";
    private LinearLayout updateCard;
    private TextView updateTitle;
    /** Home's last line: this version, and when it last moved to a newer one. */
    private TextView homeVersion;
    private TextView updateDetail;
    private Button updateButton;
    private TextView codeText;
    private TextView copyCodeLink;
    private TextView regenCodeLink;
    private LinearLayout pairingLockBox;
    private TextView pairingLockText;
    private TextView pairingUnlockLink;
    private TextView urlText;
    private TextView connectionNames;
    private TextView copyUrlLink;
    private TextView shareUrlLink;
    private LinearLayout agentGuide;
    private TextView agentHint;
    private Button setupPromptButton;
    private Button firstPromptButton;
    private TextView clientsText;
    private TextView activityText;
    private Button revokeButton;
    private LinearLayout clientsListBox;
    private String lastClientsSignature = "";
    private final Set<String> revokingClientIds = new HashSet<>();
    private Switch guardSwitch;
    private TextView guardAppsText;
    private Switch overlaySwitch;
    private Switch hubWindowSwitch;
    /** The hub window row: only on a phone that a hub may call. */
    private View hubWindowRow;
    private Button legacyScreenshotButton;
    private long legacyConsentGen;

    // Settings views
    private TextView modeFunnelSeg;
    private TextView modeTailnetSeg;
    private EditText hostInput;
    /** The confirmation for settings that arrived by intent, while it is showing. */
    private AlertDialog pendingSetupDialog;
    /** The activity log, or the question before it is cleared. */
    private AlertDialog activityDialog;
    /** The list of protected apps, while it is showing. */
    private AlertDialog guardAppsDialog;
    private TextView webhookBadge;
    private TextView ownerKeyText;
    private TextView signerText;
    private Button ownerKeyButton;
    private EditText webhookUrlInput;
    private EditText webhookSecretInput;
    private EditText webhookPackagesInput;
    private Button webhookTestButton;
    private TextView webhookStatus;
    private boolean webhookTesting;
    private TextView checksSummaryText;
    private LinearLayout checksListBox;
    private View settingsRestrictedBox;
    private SetupStep[] settingsSteps;
    private TextView scriptsBadge;
    private TextView scriptPolicyDetail;
    private TextView scriptPolicyHint;
    private TextView scriptPolicyChange;
    private LinearLayout scriptTempBox;
    private TextView scriptTempText;
    private LinearLayout scriptsListBox;
    private TextView scriptsEmpty;
    private String lastScriptsSignature = "";
    private TextView updateStatus;
    private Button updateStatusButton;
    private View updatePermissionRow;
    /** Says why Android's "install unknown apps" screen comes next. */
    private AlertDialog updatePermissionDialog;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        readPalette();
        getWindow().setBackgroundDrawable(new ColorDrawable(ground));
        // The recents thumbnail would show the pairing code to anything that
        // can capture the screen while the app switcher is open.
        if (Build.VERSION.SDK_INT >= 33) setRecentsScreenshotEnabled(false);
        else if (Build.VERSION.SDK_INT >= 30) secure(getWindow());

        scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setVerticalScrollBarEnabled(false);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setGravity(Gravity.CENTER_HORIZONTAL);
        scroll.addView(root, new ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        contentColumn = new LinearLayout(this);
        contentColumn.setOrientation(LinearLayout.VERTICAL);
        root.addView(contentColumn, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        // targetSdk 35+ draws edge to edge. Pad the ScrollView for top/side bars
        // and extend bottom padding for gesture bar & IME keyboard.
        scroll.setOnApplyWindowInsetsListener((v, insets) -> {
            int l, t, r, b;
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets i = insets.getInsets(WindowInsets.Type.systemBars()
                        | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                l = i.left;
                t = i.top;
                r = i.right;
                b = i.bottom;
            } else {
                l = insets.getSystemWindowInsetLeft();
                t = insets.getSystemWindowInsetTop();
                r = insets.getSystemWindowInsetRight();
                b = insets.getSystemWindowInsetBottom();
            }
            v.setPadding(l, t, r, 0);
            root.setPadding(dp(16), dp(12), dp(16), dp(32) + b);
            keyboardHeight = Build.VERSION.SDK_INT >= 30
                    ? insets.getInsets(WindowInsets.Type.ime()).bottom : (b > dp(160) ? b : 0);
            applyContentMaxWidth(root);
            revealFocusedField();
            return insets;
        });
        root.setPadding(dp(16), dp(12), dp(16), dp(32));
        root.addOnLayoutChangeListener((v, l, t, r, b, ol, ot, or, ob) -> {
            if ((r - l) != (or - ol)) applyContentMaxWidth(root);
        });

        contentColumn.addView(buildTopBar());

        setupContainer = buildSetupView();
        homeContainer = buildHomeView();
        settingsContainer = buildSettingsView();

        contentColumn.addView(setupContainer, topMargin(18));
        contentColumn.addView(homeContainer, topMargin(12));
        contentColumn.addView(settingsContainer, topMargin(12));

        if (Build.VERSION.SDK_INT >= 33) {
            backCallback = () -> selectTab(TAB_HOME);
        }

        setContentView(scroll);
        handleIncomingIntent(getIntent());
        BridgeService.ensureStarted(this);
        updateUi();
    }

    /**
     * Keeps a window out of the recents thumbnail on Android 11 and 12, which
     * have no setRecentsScreenshotEnabled but do let a remote client take a
     * screenshot. It also stops the owner's own screenshots of it.
     */
    private static void secure(Window w) {
        w.addFlags(WindowManager.LayoutParams.FLAG_SECURE);
    }

    @Override
    protected void onDestroy() {
        // A consent dialog that dies with this activity must not leave the
        // pending flag stuck (a configuration change keeps the dialog, and
        // its result, alive — only a real finish cancels).
        if (isFinishing()) LegacyScreenCapture.cancelConsent(legacyConsentGen);
        if (pendingSetupDialog != null) pendingSetupDialog.dismiss();
        if (activityDialog != null) activityDialog.dismiss();
        if (guardAppsDialog != null) guardAppsDialog.dismiss();
        if (updatePermissionDialog != null) updatePermissionDialog.dismiss();
        super.onDestroy();
        syncBackCallback(false);
    }

    private void syncBackCallback(boolean intercept) {
        if (Build.VERSION.SDK_INT < 33 || backCallback == null) return;
        if (intercept && !backCallbackRegistered) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                    OnBackInvokedDispatcher.PRIORITY_DEFAULT, backCallback);
            backCallbackRegistered = true;
        } else if (!intercept && backCallbackRegistered) {
            getOnBackInvokedDispatcher().unregisterOnBackInvokedCallback(backCallback);
            backCallbackRegistered = false;
        }
    }

    @Override
    @SuppressWarnings("deprecation")
    public void onBackPressed() {
        if (activeTab == TAB_SETTINGS) {
            selectTab(TAB_HOME);
            return;
        }
        super.onBackPressed();
    }

    // ---- Top bar ----------------------------------------------------------

    private View buildTopBar() {
        LinearLayout header = new LinearLayout(this);
        header.setOrientation(LinearLayout.VERTICAL);
        LinearLayout home = new LinearLayout(this);
        home.setGravity(Gravity.CENTER_VERTICAL);
        ImageView icon = new ImageView(this);
        icon.setImageResource(R.drawable.secondphone_mark);
        icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams mark = new LinearLayout.LayoutParams(dp(36), dp(36));
        mark.rightMargin = dp(10);
        home.addView(icon, mark);
        home.addView(heading(R.string.app_name, 22), weighted());
        home.addView(navButton(R.drawable.ic_settings, R.string.tab_settings, TAB_SETTINGS), wrap());
        header.addView(home);
        homeHeader = home;

        LinearLayout settings = new LinearLayout(this);
        settings.setGravity(Gravity.CENTER_VERTICAL);
        settings.addView(navButton(R.drawable.ic_back, R.string.tab_home, TAB_HOME), wrap());
        settings.addView(heading(R.string.tab_settings, 26), weighted());
        header.addView(settings);
        settingsHeader = settings;
        return header;
    }

    private View navButton(int icon, int label, int destination) {
        android.widget.ImageButton button = new android.widget.ImageButton(this);
        button.setImageResource(icon);
        button.setContentDescription(getString(label));
        button.setPadding(dp(12), dp(12), dp(12), dp(12));
        button.setBackground(ripple(Color.TRANSPARENT, 24));
        button.setOnClickListener(v -> selectTab(destination));
        return button;
    }

    private TextView heading(int label, int size) {
        TextView view = text(getString(label), size, ink, true);
        view.setAccessibilityHeading(true);
        return view;
    }

    private LinearLayout.LayoutParams weighted() {
        return new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
    }

    private boolean compactWidth() {
        android.content.res.Configuration config = getResources().getConfiguration();
        return config.screenWidthDp < 360 || config.fontScale > 1.15f;
    }

    private void selectTab(int tab) {
        if (activeTab == tab) return;
        activeTab = tab;
        syncBackCallback(activeTab == TAB_SETTINGS);
        scroll.scrollTo(0, 0);
        updateUi();
    }

    // ---- First-Run Setup View --------------------------------------------

    private LinearLayout buildSetupView() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        LinearLayout header = new LinearLayout(this);
        header.setGravity(Gravity.CENTER_VERTICAL);
        if (compactWidth()) header.setOrientation(LinearLayout.VERTICAL);
        header.addView(heading(R.string.setup_title, 25), compactWidth() ? wrap() : weighted());
        setupProgressText = text("", 14, secondary, true);
        header.addView(setupProgressText, wrap());
        container.addView(header);

        setupRestrictedBox = buildRestrictedHint();
        container.addView(setupRestrictedBox, topMargin(14));

        String[] titles = {
            getString(R.string.setup_step_notifications_initial),
            getString(R.string.setup_step_accessibility_initial),
            getString(R.string.setup_step_notification_access_initial),
            getString(R.string.setup_step_battery_initial),
            getString(R.string.setup_step_tailscale_initial)
        };
        setupSteps = new SetupStep[titles.length];
        for (int i = 0; i < titles.length; i++) {
            final int idx = i;
            setupSteps[i] = new SetupStep(i + 1, titles[i], () -> {
                manualSetupStep = (manualSetupStep == idx) ? -1 : idx;
                updateUi();
            });
            container.addView(setupSteps[i].view, topMargin(10));
        }

        tailnetSwitchHint = text(getString(R.string.setup_tailnet_switch_hint),
                14, accent, true);
        tailnetSwitchHint.setPadding(dp(16), dp(12), dp(16), dp(12));
        tailnetSwitchHint.setMinHeight(dp(48));
        tailnetSwitchHint.setGravity(Gravity.CENTER_VERTICAL);
        tailnetSwitchHint.setOnClickListener(v -> selectTab(TAB_SETTINGS));
        container.addView(tailnetSwitchHint, topMargin(6));

        setupSkipLink = text(getString(R.string.setup_continue_without_all), 14, accent, true);
        setupSkipLink.setPadding(dp(16), dp(12), dp(16), dp(12));
        setupSkipLink.setMinHeight(dp(48));
        setupSkipLink.setGravity(Gravity.CENTER_VERTICAL);
        setupSkipLink.setOnClickListener(v -> {
            getSharedPreferences(Prefs.PREFS, MODE_PRIVATE).edit()
                    .putBoolean(Prefs.KEY_SETUP_COMPLETED, true).apply();
            manualSetupStep = -1;
            updateUi();
        });
        setupSkipLink.setVisibility(View.GONE);
        container.addView(setupSkipLink, topMargin(2));

        return container;
    }

    private void applyContentMaxWidth(View parent) {
        int available = parent.getWidth() - parent.getPaddingLeft() - parent.getPaddingRight();
        if (available <= 0) {
            available = getResources().getDisplayMetrics().widthPixels - dp(32);
        }
        int target = Math.min(available, dp(MAX_CONTENT_DP));
        ViewGroup.LayoutParams lp = contentColumn.getLayoutParams();
        if (lp != null && lp.width != target) {
            lp.width = target;
            contentColumn.setLayoutParams(lp);
        }
    }

    // ---- Home View (Live / Paused Dashboard) -----------------------------

    private LinearLayout buildHomeView() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        // 1) Connection state
        statusBanner = new LinearLayout(this);
        statusBanner.setOrientation(LinearLayout.VERTICAL);
        statusBanner.setPadding(dp(20), dp(18), dp(20), dp(20));

        LinearLayout titleRow = new LinearLayout(this);
        titleRow.setGravity(Gravity.CENTER_VERTICAL);
        statusSymbol = new ImageView(this);
        statusSymbol.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        int symbolSize = dp(28 * Math.min(1.3f, getResources().getConfiguration().fontScale));
        LinearLayout.LayoutParams symbol = new LinearLayout.LayoutParams(symbolSize, symbolSize);
        symbol.rightMargin = dp(10);
        titleRow.addView(statusSymbol, symbol);
        statusSpinner = makeSpinner(accent);
        titleRow.addView(statusSpinner, new LinearLayout.LayoutParams(symbol));

        statusTitle = text("", 30, ink, true);
        statusTitle.setAccessibilityHeading(true);
        statusTitle.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        titleRow.addView(statusTitle, weighted());
        statusBanner.addView(titleRow);

        statusDetail = text("", 14, secondary, false);
        statusDetail.setLineSpacing(dp(2), 1f);
        statusBanner.addView(statusDetail, topMargin(4));
        statusActionBtn = button(getString(R.string.action_pause), false);
        statusActionBtn.setTag(null);
        if (compactWidth()) {
            statusBanner.addView(statusActionBtn, topMargin(14));
        } else {
            LinearLayout.LayoutParams action = wrap();
            action.leftMargin = dp(8);
            titleRow.addView(statusActionBtn, action);
        }
        container.addView(statusBanner);

        // 2) Inline Warning / Persistent Setup Checklist Banner (shown when permissions drop, key nears expiry, or OS killed app)
        warningBanner = new LinearLayout(this);
        warningBanner.setOrientation(LinearLayout.VERTICAL);
        warningBanner.setPadding(dp(16), dp(12), dp(14), dp(12));
        GradientDrawable wbg = new GradientDrawable();
        wbg.setCornerRadius(dp(12));
        wbg.setColor(cautionFill);
        wbg.setStroke(dp(1), cautionBorder);
        warningBanner.setBackground(wbg);

        LinearLayout warningHeader = new LinearLayout(this);
        warningHeader.setOrientation(LinearLayout.HORIZONTAL);
        warningHeader.setGravity(Gravity.CENTER_VERTICAL);

        warningText = text("", 14, caution, true);
        warningText.setLineSpacing(dp(2), 1f);
        warningActionBtn = button(getString(R.string.action_checks), false);
        warningActionBtn.setOnClickListener(v -> {
            checksExpanded = true;
            selectTab(TAB_SETTINGS);
        });
        warningHeader.addView(warningText, weighted());
        LinearLayout.LayoutParams flp = wrap();
        flp.leftMargin = dp(10);
        warningHeader.addView(warningActionBtn, flp);
        warningBanner.addView(warningHeader);

        warningChecksList = new LinearLayout(this);
        warningChecksList.setOrientation(LinearLayout.VERTICAL);
        warningChecksList.setVisibility(View.GONE);
        warningBanner.addView(warningChecksList, topMargin(8));
        container.addView(warningBanner, topMargin(12));

        // Shown only while there is a newer release.
        updateCard = card();
        updateTitle = text("", 14, ink, true);
        updateDetail = text("", 14, secondary, false);
        updateDetail.setLineSpacing(dp(2), 1f);
        updateButton = button(getString(R.string.action_update), true);
        LinearLayout updateCol = new LinearLayout(this);
        updateCol.setOrientation(LinearLayout.VERTICAL);
        updateCol.addView(updateTitle);
        updateCol.addView(updateDetail, topMargin(2));
        LinearLayout updateRow = new LinearLayout(this);
        updateRow.setGravity(Gravity.CENTER_VERTICAL);
        updateRow.addView(updateCol, weighted());
        LinearLayout.LayoutParams ulp = wrap();
        ulp.leftMargin = dp(12);
        updateRow.addView(updateButton, ulp);
        updateCard.addView(updateRow);
        updateCard.setVisibility(View.GONE);
        container.addView(updateCard, topMargin(12));

        // 3) Connect Card (Pairing Code + MCP URL)
        LinearLayout connectCard = card();

        LinearLayout codeHeader = new LinearLayout(this);
        codeHeader.setGravity(Gravity.CENTER_VERTICAL);
        codeHeader.addView(heading(R.string.pairing_code_label, 19), weighted());
        copyCodeLink = fieldAction(R.string.pairing_code_label, R.string.action_copy, false);
        copyCodeLink.setOnClickListener(v -> {
            String code = Prefs.getPairingCode(this);
            if (!code.isEmpty()) copy(getString(R.string.pairing_code_label), code, true);
            else updateUi();
        });
        regenCodeLink = fieldAction(R.string.pairing_code_label, R.string.action_new, true);
        regenCodeLink.setFilterTouchesWhenObscured(true);
        regenCodeLink.setOnClickListener(v -> {
            Prefs.rotatePairingCode(this);
            updateUi();
            Toast.makeText(this, R.string.toast_code_rotated, Toast.LENGTH_SHORT).show();
        });
        codeHeader.addView(copyCodeLink, wrap());
        connectCard.addView(codeHeader);

        codeText = text("", 28, ink, false);
        codeText.setTypeface(Typeface.create(Typeface.MONOSPACE, Typeface.BOLD));
        codeText.setLetterSpacing(0.055f);
        // Keeps the code out of accessibility trees that skip unimportant views;
        // PhoneAccessibilityService.ownSafe also redacts it as a second layer.
        codeText.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        connectCard.addView(codeText, topMargin(2));

        TextView codeHint = text(getString(R.string.pairing_code_hint),
                14, secondary, false);
        codeHint.setLineSpacing(dp(2), 1f);
        connectCard.addView(codeHint, topMargin(6));
        regenCodeLink.setBackground(ripple(controlColor, 14));
        regenCodeLink.setPadding(dp(10), dp(8), dp(10), dp(8));
        connectCard.addView(regenCodeLink, topMargin(10));

        // Shown only while wrong codes have locked pairing. Anyone who can
        // reach the consent page can cause the lock; only this button lifts it.
        pairingLockBox = new LinearLayout(this);
        pairingLockBox.setGravity(Gravity.CENTER_VERTICAL);
        pairingLockText = text("", 14, caution, true);
        pairingLockText.setLineSpacing(dp(2), 1f);
        pairingLockBox.addView(pairingLockText, weighted());
        pairingUnlockLink = inlineAction(getString(R.string.action_unlock), accent, true);
        pairingUnlockLink.setFilterTouchesWhenObscured(true);
        pairingUnlockLink.setOnClickListener(v -> unlockPairing());
        pairingLockBox.addView(pairingUnlockLink, wrap());
        pairingLockBox.setVisibility(View.GONE);
        connectCard.addView(pairingLockBox, topMargin(6));

        addDivider(connectCard, 16);

        LinearLayout urlHeader = new LinearLayout(this);
        urlHeader.setGravity(Gravity.CENTER_VERTICAL);
        urlHeader.addView(heading(R.string.mcp_url_label, 17), weighted());
        copyUrlLink = fieldAction(R.string.mcp_url_label, R.string.action_copy, false);
        copyUrlLink.setOnClickListener(v -> copy(getString(R.string.mcp_url_label), BridgeState.get().mcpUrl, false));
        shareUrlLink = fieldAction(R.string.mcp_url_label, R.string.action_share, true);
        shareUrlLink.setOnClickListener(v -> {
            Intent send = new Intent(Intent.ACTION_SEND);
            send.setType("text/plain");
            send.putExtra(Intent.EXTRA_TEXT, BridgeState.get().mcpUrl);
            startActivity(Intent.createChooser(send, getString(R.string.mcp_url_share_title)));
        });
        urlHeader.addView(copyUrlLink, wrap());
        urlHeader.addView(shareUrlLink, wrap());
        connectCard.addView(urlHeader, topMargin(10));

        connectionNames = text("", 15, ink, false);
        connectionNames.setTypeface(Typeface.MONOSPACE);
        connectionNames.setLineSpacing(dp(4), 1f);
        connectCard.addView(connectionNames, topMargin(6));

        urlText = text("", 14, ink, false);
        urlText.setTypeface(Typeface.MONOSPACE);
        urlText.setTextIsSelectable(true);
        urlText.setLineSpacing(dp(2), 1f);
        connectCard.addView(urlText, topMargin(2));

        agentGuide = new LinearLayout(this);
        agentGuide.setOrientation(LinearLayout.VERTICAL);
        agentGuide.setGravity(Gravity.CENTER_HORIZONTAL);
        agentHint = text("", 14, secondary, false);
        agentHint.setLineSpacing(dp(2), 1f);
        agentGuide.addView(agentHint, topMargin(12));
        firstPromptButton = button(getString(R.string.action_copy_first_prompt), false);
        setupPromptButton = button(getString(R.string.action_copy_setup_prompt), false);
        agentGuide.addView(buttonRow(firstPromptButton, setupPromptButton), topMargin(12));
        connectCard.addView(agentGuide);
        container.addView(connectCard, topMargin(14));

        // 4) Access & Protection Card
        LinearLayout clientsCard = card();

        clientsText = text("", 14, secondary, false);
        clientsText.setLineSpacing(dp(2), 1f);
        revokeButton = dangerButton(getString(R.string.action_revoke_all));
        revokeButton.setOnClickListener(v -> confirmRevokeAll());
        clientsCard.addView(settingRow(heading(R.string.clients_label, 19), clientsText, revokeButton));

        clientsListBox = new LinearLayout(this);
        clientsListBox.setOrientation(LinearLayout.VERTICAL);
        clientsListBox.setVisibility(View.GONE);
        clientsCard.addView(clientsListBox, topMargin(10));
        container.addView(clientsCard, topMargin(14));

        LinearLayout accessCard = card();
        accessCard.addView(heading(R.string.access_card_title, 19));

        TextView guardDesc = text(getString(R.string.guard_desc),
                14, secondary, false);
        guardDesc.setLineSpacing(dp(2), 1f);
        guardSwitch = labeledSwitch(getString(R.string.guard_title));
        guardSwitch.setChecked(Prefs.sensitiveGuardEnabled(this));
        guardSwitch.setOnCheckedChangeListener((v, on) -> {
            Prefs.setSensitiveGuard(this, on);
            Toast.makeText(this, on ? R.string.toast_guard_on : R.string.toast_guard_off, Toast.LENGTH_SHORT).show();
        });
        accessCard.addView(settingRow(getString(R.string.guard_title), guardDesc, guardSwitch), topMargin(14));
        guardAppsText = text("", 14, secondary, false);
        TextView changeGuardApps = inlineAction(getString(R.string.action_change), accent, true);
        changeGuardApps.setOnClickListener(v -> showGuardApps());
        accessCard.addView(settingRow(getString(R.string.guard_apps_title), guardAppsText, changeGuardApps),
                topMargin(10));

        hubWindowSwitch = labeledSwitch(getString(R.string.hub_window_title));
        hubWindowSwitch.setChecked(Prefs.hubWindowEnabled(this));
        hubWindowSwitch.setOnCheckedChangeListener((v, on) -> {
            Prefs.setHubWindow(this, on);
            ControlClient.setHubWindow(on, on);
        });
        hubWindowRow = settingRow(getString(R.string.hub_window_title),
                text(getString(R.string.hub_window_desc), 14, secondary, false), hubWindowSwitch);
        accessCard.addView(hubWindowRow, topMargin(10));

        if (LegacyScreenCapture.isLegacy()) {
            // Android 10 and older: screenshots need MediaProjection consent,
            // granted here by the user — never triggered remotely.
            addDivider(accessCard, 14);
            TextView legacyDesc = text(getString(R.string.legacy_screenshot_desc),
                    14, secondary, false);
            legacyDesc.setLineSpacing(dp(2), 1f);
            legacyScreenshotButton = button(getString(R.string.legacy_screenshot_enable), true);
            legacyScreenshotButton.setOnClickListener(v -> requestLegacyScreenshotConsent());
            accessCard.addView(settingRow(getString(R.string.legacy_screenshot_title),
                    legacyDesc, legacyScreenshotButton), topMargin(14));
        }

        addDivider(accessCard, 14);

        TextView overlayDesc = text(getString(R.string.overlay_desc),
                14, secondary, false);
        overlayDesc.setLineSpacing(dp(2), 1f);
        overlaySwitch = labeledSwitch(getString(R.string.overlay_title));
        overlaySwitch.setChecked(Prefs.showOverlayEnabled(this));
        overlaySwitch.setOnCheckedChangeListener((v, on) -> {
            Prefs.setShowOverlay(this, on);
            Toast.makeText(this, on ? R.string.toast_overlay_on : R.string.toast_overlay_off, Toast.LENGTH_SHORT).show();
        });
        accessCard.addView(settingRow(getString(R.string.overlay_title), overlayDesc, overlaySwitch), topMargin(14));

        addDivider(accessCard, 14);

        activityText = text("", 14, secondary, false);
        activityText.setLineSpacing(dp(2), 1f);
        activityText.setId(R.id.activity_log);
        TextView viewActivity = inlineAction(getString(R.string.action_view), accent, true);
        viewActivity.setOnClickListener(v -> showActivity());
        accessCard.addView(settingRow(getString(R.string.activity_title), activityText, viewActivity), topMargin(14));

        container.addView(accessCard, topMargin(14));

        homeVersion = text("", 13, secondary, false);
        homeVersion.setGravity(Gravity.CENTER_HORIZONTAL);
        container.addView(homeVersion, topMargin(14));
        return container;
    }

    // ---- Settings View ---------------------------------------------------

    private LinearLayout buildSettingsView() {
        LinearLayout container = new LinearLayout(this);
        container.setOrientation(LinearLayout.VERTICAL);

        // 1) Network & Hostname Card
        LinearLayout netCard = card();
        netCard.addView(heading(R.string.settings_network_title, 19));

        if (Prefs.MODE_RELAY.equals(Prefs.networkMode(this))) {
            netCard.addView(text(getString(R.string.relay_settings_description), 14, secondary, false), topMargin(8));
            netCard.addView(text(getString(R.string.relay_address_label), 14, secondary, true), topMargin(14));
            EditText relayInput = field(Prefs.relayAddress(this), "", InputType.TYPE_CLASS_TEXT
                    | InputType.TYPE_TEXT_VARIATION_URI | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            Button saveRelay = button(getString(R.string.action_save_and_restart), false);
            saveRelay.setOnClickListener(v -> {
                String address = RelayAddress.normalize(relayInput.getText().toString());
                if (address.isEmpty() || !BridgeService.setRelayAddress(this, address)) {
                    Toast.makeText(this, R.string.relay_invalid_address, Toast.LENGTH_SHORT).show();
                    return;
                }
                relayInput.setText(address);
                relayInput.clearFocus();
                updateUi();
            });
            netCard.addView(relayInput, fieldParams());
            netCard.addView(saveRelay, topMargin(12));
        } else {
        LinearLayout modeRow = new LinearLayout(this);
        modeRow.setOrientation(LinearLayout.HORIZONTAL);
        modeRow.setPadding(dp(3), dp(3), dp(3), dp(3));
        GradientDrawable mbg = new GradientDrawable();
        mbg.setCornerRadius(dp(10));
        mbg.setColor(ground);
        mbg.setStroke(dp(1), dividerColor);
        modeRow.setBackground(mbg);

        modeFunnelSeg = modeSegment(getString(R.string.mode_public_funnel));
        modeFunnelSeg.setOnClickListener(v -> switchMode(Prefs.MODE_FUNNEL));
        modeTailnetSeg = modeSegment(getString(R.string.mode_tailnet_only));
        modeTailnetSeg.setOnClickListener(v -> switchMode(Prefs.MODE_TAILNET));
        modeRow.addView(modeFunnelSeg, weighted());
        LinearLayout.LayoutParams mlp = weighted();
        mlp.leftMargin = dp(4);
        modeRow.addView(modeTailnetSeg, mlp);
        netCard.addView(modeRow, topMargin(12));

        TextView modeHint = text(getString(R.string.settings_network_mode_hint), 14, secondary, false);
        modeHint.setLineSpacing(dp(2), 1f);
        netCard.addView(modeHint, topMargin(8));

        addDivider(netCard, 16);
        netCard.addView(text(getString(R.string.settings_hostname_label), 14, secondary, true), topMargin(14));

        SharedPreferences sp = getSharedPreferences(Prefs.PREFS, MODE_PRIVATE);
        hostInput = field(sp.getString(Prefs.KEY_HOSTNAME, Prefs.DEFAULT_HOSTNAME), "",
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI
                        | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        Button saveHost = button(getString(R.string.action_save_and_restart), false);
        saveHost.setOnClickListener(v -> saveHostname());

        netCard.addView(hostInput, fieldParams());
        netCard.addView(saveHost, topMargin(12));

        addDivider(netCard, 16);
        TextView resetDesc = text(getString(R.string.settings_reset_tailscale_desc), 14, secondary, false);
        resetDesc.setLineSpacing(dp(2), 1f);
        Button resetTailscale = dangerButton(getString(R.string.action_reset));
        resetTailscale.setOnClickListener(v -> confirmResetTailscale());
        netCard.addView(settingRow(getString(R.string.settings_reset_tailscale_title), resetDesc, resetTailscale),
                topMargin(14));
        }
        container.addView(netCard);

        LinearLayout displayCard = card();
        String keepTitle = getString(R.string.keep_screen_on_title);
        TextView keepDesc = text(getString(R.string.keep_screen_on_detail), 14, secondary, false);
        keepDesc.setLineSpacing(dp(2), 1f);
        Switch keepScreen = labeledSwitch(keepTitle);
        keepScreen.setChecked(Prefs.keepScreenOn(this));
        keepScreen.setOnCheckedChangeListener((v, on) -> Prefs.setKeepScreenOn(this, on));
        displayCard.addView(settingRow(keepTitle, keepDesc, keepScreen));
        container.addView(displayCard, topMargin(14));

        // 2) Notification Webhook Card
        LinearLayout hookCard = card();
        LinearLayout hookHeader = new LinearLayout(this);
        hookHeader.setGravity(Gravity.CENTER_VERTICAL);
        hookHeader.addView(heading(R.string.settings_webhook_title, 19), weighted());
        webhookBadge = text("", 14, secondary, true);
        hookHeader.addView(webhookBadge, wrap());
        hookCard.addView(hookHeader);

        TextView hookDesc = text(getString(R.string.settings_webhook_desc),
                14, secondary, false);
        hookDesc.setLineSpacing(dp(2), 1f);
        hookCard.addView(hookDesc, topMargin(4));

        hookCard.addView(text(getString(R.string.settings_webhook_url_label), 14, secondary, true), topMargin(14));
        // Visible-password keeps the URL readable here while PhoneAccessibilityService
        // treats it as a password field and never reads it back to remote clients.
        webhookUrlInput = field(Prefs.webhookUrl(this), getString(R.string.settings_webhook_url_hint),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
                        | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        hookCard.addView(webhookUrlInput, fieldParams());

        hookCard.addView(text(getString(R.string.settings_webhook_secret_label), 14, secondary, true), topMargin(12));
        webhookSecretInput = field(Prefs.webhookSecret(this), getString(R.string.settings_webhook_secret_hint),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        hookCard.addView(webhookSecretInput, fieldParams());

        hookCard.addView(text(getString(R.string.settings_webhook_packages_label), 14, secondary, true), topMargin(12));
        webhookPackagesInput = field(Prefs.webhookPackages(this), getString(R.string.settings_webhook_packages_hint),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI
                        | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        hookCard.addView(webhookPackagesInput, fieldParams());
        hookCard.addView(text(getString(R.string.settings_webhook_packages_desc), 14, secondary, false),
                topMargin(6));

        Button saveHook = button(getString(R.string.action_save), false);
        saveHook.setOnClickListener(v -> saveWebhook(true));
        webhookTestButton = button(getString(R.string.action_send_test), false);
        webhookTestButton.setOnClickListener(v -> sendTestWebhook());
        hookCard.addView(buttonRow(saveHook, webhookTestButton), topMargin(14));

        webhookStatus = text("", 14, secondary, false);
        webhookStatus.setLineSpacing(dp(2), 1f);
        hookCard.addView(webhookStatus, topMargin(10));
        container.addView(hookCard, topMargin(14));

        container.addView(buildScriptsCard(), topMargin(14));
        container.addView(buildOwnerKeyCard(), topMargin(14));
        container.addView(buildUpdatesCard(), topMargin(14));

        // 3) System Checks Card (collapsible)
        LinearLayout checksCard = card();
        LinearLayout checksHeader = new LinearLayout(this);
        checksHeader.setGravity(Gravity.CENTER_VERTICAL);
        checksHeader.setMinimumHeight(dp(48));
        checksHeader.addView(heading(R.string.settings_checks_title, 19), weighted());
        checksSummaryText = text("", 13, accent, true);
        checksHeader.addView(checksSummaryText, wrap());
        checksHeader.setBackground(ripple(Color.TRANSPARENT, 14));
        checksHeader.setOnClickListener(v -> {
            checksExpanded = !checksExpanded;
            updateUi();
        });
        checksCard.addView(checksHeader);

        checksListBox = new LinearLayout(this);
        checksListBox.setOrientation(LinearLayout.VERTICAL);

        settingsRestrictedBox = buildRestrictedHint();
        checksListBox.addView(settingsRestrictedBox, topMargin(12));

        String[] titles = {
            getString(R.string.setup_step_notifications_title),
            getString(R.string.setup_step_accessibility_title),
            getString(R.string.setup_step_notification_access_title),
            getString(R.string.setup_step_battery_title),
            getString(R.string.ts_step_title_funnel)
        };
        settingsSteps = new SetupStep[titles.length];
        for (int i = 0; i < titles.length; i++) {
            settingsSteps[i] = new SetupStep(i + 1, titles[i], null);
            checksListBox.addView(settingsSteps[i].view, topMargin(10));
        }
        checksCard.addView(checksListBox);
        container.addView(checksCard, topMargin(14));

        // 4) Version & security footer
        TextView footer = text(getString(Prefs.MODE_RELAY.equals(Prefs.networkMode(this))
                ? R.string.relay_settings_footer : R.string.settings_footer, appVersionName()),
                14, hintColor, false);
        footer.setGravity(Gravity.CENTER_HORIZONTAL);
        container.addView(footer, topMargin(20));

        return container;
    }

    /** The owner key tsfunnel holds: who else, besides the pairing code, can approve a client. */
    private LinearLayout buildOwnerKeyCard() {
        LinearLayout card = card();
        card.addView(heading(R.string.settings_owner_key_title, 19));
        TextView desc = text(getString(R.string.owner_key_desc), 14, secondary, false);
        desc.setLineSpacing(dp(2), 1f);
        card.addView(desc, topMargin(4));
        ownerKeyText = text("", 14, ink, false);
        ownerKeyText.setLineSpacing(dp(2), 1f);
        card.addView(ownerKeyText, topMargin(12));
        ownerKeyButton = dangerButton(getString(R.string.action_owner_unpin));
        ownerKeyButton.setFilterTouchesWhenObscured(true);
        ownerKeyButton.setOnClickListener(v -> confirmOwnerUnpin());
        card.addView(ownerKeyButton, topMargin(12));
        return card;
    }

    private String ownerKeyLine(BridgeState st) {
        if (st.ownerPinPrefix.isEmpty()) return getString(R.string.owner_key_none);
        SimpleDateFormat when = new SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.US);
        String line = getString(R.string.owner_key_pinned, st.ownerPinPrefix, when.format(new Date(st.ownerPinnedAt)));
        if (st.ownerPolicySerial <= 0L) return line + "\n" + getString(R.string.owner_key_no_policy);
        return line + "\n" + getString(st.ownerPolicyOn ? R.string.owner_key_policy_on : R.string.owner_key_policy_off,
                st.ownerPolicySerial, when.format(new Date(st.ownerPolicyExpires * 1000L)));
    }

    private void confirmOwnerUnpin() {
        askDanger(new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_owner_unpin_title)
                .setMessage(R.string.dialog_owner_unpin_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_owner_unpin, (dialog, which) -> unpinOwner()));
    }

    private void unpinOwner() {
        setEnabled(ownerKeyButton, false);
        new Thread(() -> {
            String message;
            try {
                ControlClient.unpinOwner();
                message = getString(R.string.toast_owner_unpinned);
            } catch (Exception e) {
                message = getString(R.string.toast_owner_unpin_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_LONG).show();
                setEnabled(ownerKeyButton, true);
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-owner-unpin").start();
    }

    private LinearLayout buildUpdatesCard() {
        LinearLayout card = card();
        card.addView(heading(R.string.settings_updates_title, 19));

        updateStatus = text("", 14, secondary, false);
        updateStatus.setLineSpacing(dp(2), 1f);
        updateStatusButton = button(getString(R.string.action_check_now), false);
        card.addView(settingRow(getString(R.string.update_version_label), updateStatus, updateStatusButton),
                topMargin(14));

        // Shown only while the permission is missing. An agent's update needs it
        // in advance: nobody may be there to give it then.
        TextView permissionDesc = text(getString(R.string.update_permission_desc), 14, secondary, false);
        permissionDesc.setLineSpacing(dp(2), 1f);
        Button allow = button(getString(R.string.action_allow), false);
        allow.setOnClickListener(v -> openInstallPermission());
        updatePermissionRow = settingRow(getString(R.string.update_permission_title), permissionDesc, allow);
        card.addView(updatePermissionRow, topMargin(14));

        // Who signed this copy, to compare with the fingerprint the README gives.
        addDivider(card, 14);
        card.addView(text(getString(R.string.update_signer_label), 16, ink, false), topMargin(14));
        signerText = text("", 14, secondary, false);
        signerText.setLineSpacing(dp(2), 1f);
        signerText.setTextIsSelectable(true);
        card.addView(signerText, topMargin(2));

        addDivider(card, 14);
        card.addView(text(getString(R.string.update_mode_title), 16, ink, false), topMargin(14));
        TextView modeDesc = text(getString(R.string.update_mode_desc), 14, secondary, false);
        modeDesc.setLineSpacing(dp(2), 1f);
        card.addView(modeDesc, topMargin(2));
        RadioGroup modes = new RadioGroup(this);
        String[] modeValues = {UpdateRules.MODE_AUTO, UpdateRules.MODE_NOTIFY, UpdateRules.MODE_OFF};
        int[] modeLabels = {R.string.update_mode_auto, R.string.update_mode_notify, R.string.update_mode_off};
        String current = Prefs.updateMode(this);
        for (int i = 0; i < modeValues.length; i++) {
            RadioButton b = new RadioButton(this);
            b.setId(View.generateViewId());
            b.setText(modeLabels[i]);
            b.setTextColor(ink);
            b.setTextSize(15);
            b.setMinHeight(dp(48));
            b.setButtonTintList(ColorStateList.valueOf(accent));
            final String value = modeValues[i];
            modes.addView(b);
            if (value.equals(current)) modes.check(b.getId());
            b.setOnCheckedChangeListener((v, on) -> {
                if (!on) return;
                Prefs.setUpdateMode(this, value);
                if (!UpdateRules.MODE_OFF.equals(value)) Updater.checkNow(this);
                updateUi();
            });
        }
        card.addView(modes, topMargin(6));
        addDivider(card, 14);
        card.addView(switchRow(R.string.update_agents_title, R.string.update_agents_desc,
                Prefs.agentUpdatesEnabled(this), on -> Prefs.setAgentUpdates(this, on)), topMargin(14));
        return card;
    }

    private Switch labeledSwitch(String title) {
        Switch toggle = new Switch(this);
        int[][] states = {{android.R.attr.state_checked}, {}};
        toggle.setThumbTintList(new ColorStateList(states, new int[] {accent, secondary}));
        toggle.setTrackTintList(new ColorStateList(states, new int[] {withAlpha(accent, 0x66), dividerColor}));
        toggle.setMinHeight(dp(48));
        toggle.setMinWidth(dp(48));
        toggle.setContentDescription(title);
        return toggle;
    }

    private View switchRow(int title, int desc, boolean checked, Consumer<Boolean> changed) {
        TextView detail = text(getString(desc), 14, secondary, false);
        detail.setLineSpacing(dp(2), 1f);
        Switch toggle = labeledSwitch(getString(title));
        toggle.setChecked(checked);
        toggle.setOnCheckedChangeListener((v, on) -> changed.accept(on));
        return settingRow(getString(title), detail, toggle);
    }

    private View buildRestrictedHint() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(14), dp(12), dp(14), dp(14));
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(12));
        bg.setColor(cautionFill);
        bg.setStroke(dp(1), cautionBorder);
        box.setBackground(bg);

        box.addView(text(getString(R.string.setup_restricted_title), 14, caution, true));
        TextView body = text(getString(R.string.setup_restricted_body),
                14, ink, false);
        body.setLineSpacing(dp(2), 1f);
        box.addView(body, topMargin(4));
        Button open = button(getString(R.string.setup_restricted_action), false);
        open.setOnClickListener(v -> open(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, packageUri()), null));
        box.addView(open, topMargin(10, true));
        return box;
    }

    // ---- State Sync -------------------------------------------------------

    private void updateUi() {
        MainUi ui = MainUi.of(readUiInputs());
        if (ui.markSetupCompleted) {
            getSharedPreferences(Prefs.PREFS, MODE_PRIVATE).edit()
                    .putBoolean(Prefs.KEY_SETUP_COMPLETED, true).apply();
        }
        manualSetupStep = ui.manualSetupStep;
        render(ui);
    }

    /** Reads everything one pass over the screen depends on. */
    private MainUi.Inputs readUiInputs() {
        MainUi.Inputs in = new MainUi.Inputs();
        // One snapshot for the whole pass, so the screen never mixes two states.
        in.st = BridgeState.get();
        in.tailnetOnly = Prefs.MODE_TAILNET.equals(Prefs.networkMode(this));
        in.relayMode = Prefs.MODE_RELAY.equals(Prefs.networkMode(this));
        in.paused = Prefs.isPaused(this);

        in.notifOk = notificationsAllowed();
        in.accessOk = PhoneAccessibilityService.instance != null;
        in.listenerOk = NotificationBridgeService.instance != null;
        in.listenerGranted = NotificationBridgeService.isGranted(this);
        PowerManager pm = (PowerManager) getSystemService(POWER_SERVICE);
        in.batteryOk = pm != null && pm.isIgnoringBatteryOptimizations(getPackageName());
        BridgeService.refreshPowerAndDataState(this);

        in.setupCompletedOnce = getSharedPreferences(Prefs.PREFS, MODE_PRIVATE)
                .getBoolean(Prefs.KEY_SETUP_COMPLETED, false);
        in.activeTab = activeTab;
        in.manualSetupStep = manualSetupStep;
        in.checksExpanded = checksExpanded;
        in.sdk = Build.VERSION.SDK_INT;
        in.elapsedNow = SystemClock.elapsedRealtime();
        in.nowSeconds = System.currentTimeMillis() / 1000L;
        in.pairingCode = Prefs.getPairingCode(this);
        in.guardOn = Prefs.sensitiveGuardEnabled(this);
        in.overlayOn = Prefs.showOverlayEnabled(this);
        in.webhookConfigured = !Prefs.webhookUrl(this).isEmpty();
        in.webhookTesting = webhookTesting;
        in.appVersion = Updater.currentVersion(this);
        in.updateBlocker = Updater.blocker(this, false);
        in.updateCheckedTime = in.st.updateCheckedAt > 0L ? formatDateTime(in.st.updateCheckedAt) : "";
        long lastUpdate = getSharedPreferences(Prefs.PREFS, MODE_PRIVATE).getLong(Prefs.KEY_UPDATE_LAST_AT, 0L);
        in.lastUpdatedTime = lastUpdate > 0L ? formatDateTime(lastUpdate) : "";
        in.strings = AndroidStrings.of(this);
        return in;
    }

    /** Draws what {@link MainUi} worked out. */
    private void render(MainUi ui) {
        setupContainer.setVisibility(ui.showFirstRunSetup ? View.VISIBLE : View.GONE);
        homeContainer.setVisibility(ui.activeTab == TAB_HOME && !ui.showFirstRunSetup ? View.VISIBLE : View.GONE);
        settingsContainer.setVisibility(ui.activeTab == TAB_SETTINGS ? View.VISIBLE : View.GONE);

        homeHeader.setVisibility(ui.activeTab == TAB_HOME ? View.VISIBLE : View.GONE);
        settingsHeader.setVisibility(ui.activeTab == TAB_SETTINGS ? View.VISIBLE : View.GONE);

        // ---- First-Run Setup
        Runnable tsRun = runner(ui.tsRun);
        setText(setupProgressText, getString(R.string.setup_progress, ui.done));
        setupRestrictedBox.setVisibility(
                ui.needRestricted && (ui.activeSetupIdx == 1 || ui.activeSetupIdx == 2) ? View.VISIBLE : View.GONE);

        bindStep(setupSteps[0], ui.notifOk ? DONE : TODO, ui.activeSetupIdx == 0,
                getString(R.string.setup_step_notifications_title),
                getString(R.string.setup_step_notifications_desc),
                getString(R.string.setup_step_notifications_action), true, this::requestNotifications, null, null);
        bindStep(setupSteps[1], ui.accessOk ? DONE : TODO, ui.activeSetupIdx == 1,
                getString(R.string.setup_step_accessibility_title),
                getString(R.string.setup_step_accessibility_desc),
                getString(R.string.setup_step_accessibility_action), true,
                () -> open(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS), null), null, null);
        bindStep(setupSteps[2], ui.listenerOk ? DONE : TODO, ui.activeSetupIdx == 2,
                getString(R.string.setup_step_notification_access_title),
                getString(ui.listenerGranted && !ui.listenerOk
                        ? R.string.setup_step_notification_access_unbound_desc
                        : R.string.setup_step_notification_access_desc),
                getString(R.string.setup_step_notification_access_action), true,
                () -> open(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS), null), null, null);
        bindStep(setupSteps[3], ui.batteryOk ? DONE : TODO, ui.activeSetupIdx == 3,
                getString(R.string.setup_step_battery_title),
                getString(R.string.setup_step_battery_desc),
                getString(R.string.setup_step_battery_action), true, this::requestBatteryExemption, null, null);
        bindStep(setupSteps[4], ui.tsState, ui.activeSetupIdx == 4,
                ui.tsTitle, ui.tsDesc, ui.tsAction, ui.tsPrimary, tsRun, ui.tsSubDone, ui.tsSubProgress);
        tailnetSwitchHint.setVisibility(!ui.relayMode && !ui.live && !ui.tailnetOnly ? View.VISIBLE : View.GONE);
        setupSkipLink.setVisibility(ui.canSkipSetup ? View.VISIBLE : View.GONE);

        // ---- Home Hero Banner
        styleStatus(ui);
        setText(statusTitle, ui.statusTitle);
        setText(statusDetail, ui.statusDetail);
        setText(statusActionBtn, ui.statusAction);
        styleButton(statusActionBtn, ui.statusPrimary);
        Runnable statusRun = runner(ui.statusRun);
        statusActionBtn.setOnClickListener(v -> statusRun.run());

        // Home warning banner when a permission drops, Tailscale key expiry is
        // close, or Android killed the app.
        if (ui.warningVisible) {
            warningBanner.setVisibility(View.VISIBLE);
            setText(warningText, ui.warningText);
            setText(warningActionBtn, ui.warningAction);
            Runnable warningRun = runner(ui.warningRun);
            warningActionBtn.setOnClickListener(v -> warningRun.run());
            renderMissingChecks(ui.missingChecks);
        } else {
            warningBanner.setVisibility(View.GONE);
            renderMissingChecks(null);
        }

        updateCard.setVisibility(ui.updateVisible ? View.VISIBLE : View.GONE);
        if (ui.updateVisible) {
            setText(updateTitle, ui.updateTitle);
            setText(updateDetail, ui.updateDetail);
            updateDetail.setTextColor(textOf(ui.updateDetailTone));
            updateButton.setVisibility(ui.updateAction != null ? View.VISIBLE : View.GONE);
            if (ui.updateAction != null) bindButton(updateButton, ui.updateAction, ui.updateRun);
        }

        // Home Connect & Access cards
        boolean canOpen = ui.pairingLockText == null;
        boolean hasCode = canOpen && !ui.codeText.isEmpty();
        setText(codeText, hasCode ? ui.codeText : "");
        codeText.setVisibility(hasCode ? View.VISIBLE : View.GONE);
        copyCodeLink.setVisibility(hasCode ? View.VISIBLE : View.GONE);
        regenCodeLink.setVisibility(canOpen && !hasCode ? View.VISIBLE : View.GONE);
        if (ui.pairingLockText != null) {
            setText(pairingLockText, ui.pairingLockText);
            pairingLockBox.setVisibility(View.VISIBLE);
        } else {
            pairingLockBox.setVisibility(View.GONE);
        }

        connectionNames.setVisibility(ui.connectionNames == null ? View.GONE : View.VISIBLE);
        if (ui.connectionNames != null) setText(connectionNames, ui.connectionNames);
        setText(urlText, ui.urlText);
        urlText.setTextColor(ui.hasUrl ? ink : secondary);
        setEnabled(copyUrlLink, ui.hasUrl);
        setEnabled(shareUrlLink, ui.hasUrl);

        agentGuide.setVisibility(ui.setupPrompt != null || ui.firstPrompt != null ? View.VISIBLE : View.GONE);
        if (ui.agentHint != null) setText(agentHint, ui.agentHint);
        bindPrompt(setupPromptButton, ui.setupPrompt);
        bindPrompt(firstPromptButton, ui.firstPrompt);
        styleButton(setupPromptButton, ui.firstPrompt == null);

        setText(clientsText, ui.clientsText);
        setEnabled(revokeButton, ui.canRevoke);
        renderClientsList(ui.clientList);
        setText(activityText, ui.st.activityLastAt <= 0L ? getString(R.string.activity_desc)
                : getString(R.string.activity_last, formatDateTime(ui.st.activityLastAt), ui.st.activityLastClient));
        if (guardSwitch.isChecked() != ui.guardOn) {
            guardSwitch.setChecked(ui.guardOn);
        }
        setText(guardAppsText, guardAppsSummary());
        if (overlaySwitch.isChecked() != ui.overlayOn) {
            overlaySwitch.setChecked(ui.overlayOn);
        }
        if (legacyScreenshotButton != null) {
            BridgeState bs = ui.st;
            if (bs.legacyScreenshotReady) {
                setText(legacyScreenshotButton, getString(R.string.legacy_screenshot_enabled));
                setEnabled(legacyScreenshotButton, false);
            } else if (bs.legacyConsentPending) {
                setText(legacyScreenshotButton, getString(R.string.legacy_screenshot_waiting));
                setEnabled(legacyScreenshotButton, false);
            } else {
                setText(legacyScreenshotButton, getString(R.string.legacy_screenshot_enable));
                // Paused: consent would only be refused after the dialog.
                setEnabled(legacyScreenshotButton, !ui.paused);
            }
        }

        // ---- Settings views
        if (modeFunnelSeg != null) styleModeSegment(modeFunnelSeg, !ui.tailnetOnly);
        if (modeTailnetSeg != null) styleModeSegment(modeTailnetSeg, ui.tailnetOnly);

        setText(webhookBadge, ui.webhookBadge);
        webhookBadge.setTextColor(textOf(ui.webhookBadgeTone));
        setText(webhookStatus, ui.webhookLine);
        webhookStatus.setTextColor(textOf(ui.webhookLineTone));
        setEnabled(webhookTestButton, ui.webhookTestEnabled);

        String signer = UpdateRules.fingerprint(Updater.ownCert(this));
        boolean officialSigner = !UpdateRules.NOT_OFFICIAL.equals(Updater.blocker(this, false));
        setText(signerText, (signer.isEmpty() ? getString(R.string.update_signer_unknown) : signer) + "\n"
                + getString(officialSigner ? R.string.update_signer_official : R.string.update_signer_not_official));
        signerText.setTextColor(officialSigner ? secondary : caution);

        setText(ownerKeyText, ownerKeyLine(ui.st));
        ownerKeyButton.setVisibility(ui.st.ownerPinPrefix.isEmpty() ? View.GONE : View.VISIBLE);

        setText(updateStatus, ui.updateStatus);
        setText(homeVersion, ui.homeVersion);
        // A hub has nothing to limit on itself; the switch belongs to the phones behind it.
        hubWindowRow.setVisibility(BridgeState.get().hubPinCount > 0 || Prefs.hubWindowEnabled(this) ? View.VISIBLE : View.GONE);
        updateStatus.setTextColor(textOf(ui.updateStatusTone));
        bindButton(updateStatusButton, ui.updateStatusAction, ui.updateStatusRun);
        updatePermissionRow.setVisibility(ui.updatePermissionMissing ? View.VISIBLE : View.GONE);

        checksListBox.setVisibility(ui.showChecks ? View.VISIBLE : View.GONE);
        setText(checksSummaryText, ui.checksSummary);
        checksSummaryText.setTextColor(textOf(ui.checksTone));
        settingsRestrictedBox.setVisibility(ui.needRestricted ? View.VISIBLE : View.GONE);

        bindStep(settingsSteps[0], ui.notifOk ? DONE : TODO, !ui.notifOk,
                getString(R.string.setup_step_notifications_title),
                getString(R.string.checks_notifications_desc),
                getString(R.string.action_allow), false, this::requestNotifications, null, null);
        bindStep(settingsSteps[1], ui.accessOk ? DONE : TODO, !ui.accessOk,
                getString(R.string.setup_step_accessibility_title),
                getString(R.string.checks_accessibility_desc),
                getString(R.string.action_open_settings), false,
                () -> open(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS), null), null, null);
        bindStep(settingsSteps[2], ui.listenerOk ? DONE : TODO, !ui.listenerOk,
                getString(R.string.setup_step_notification_access_title),
                getString(ui.listenerGranted && !ui.listenerOk
                        ? R.string.setup_step_notification_access_unbound_desc
                        : R.string.checks_notification_access_desc),
                getString(R.string.action_open_settings), false,
                () -> open(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS), null), null, null);
        bindStep(settingsSteps[3], ui.batteryOk ? DONE : TODO, !ui.batteryOk,
                getString(R.string.setup_step_battery_title),
                getString(R.string.checks_battery_desc),
                getString(R.string.action_allow), false, this::requestBatteryExemption, null, null);
        bindStep(settingsSteps[4], ui.tsState, !ui.live,
                ui.tsTitle, ui.tsDesc, ui.tsAction, ui.tsPrimary, tsRun, ui.tsSubDone, ui.tsSubProgress);
        renderScripts(ui.st);
    }

    /** Gives a button its label and what a tap does; without an action it stays visible but off. */
    private void bindButton(Button button, String label, MainUi.Action action) {
        Runnable run = runner(action);
        setText(button, label);
        setEnabled(button, run != null);
        button.setOnClickListener(run == null ? null : v -> run.run());
    }

    /** What a tap on a button {@link MainUi} described does. Null when there is nothing to tap. */
    private Runnable runner(MainUi.Action action) {
        if (action == null) return null;
        String url = action.url;
        switch (action.act) {
            case TOGGLE_PAUSE:
                return this::togglePause;
            case OPEN_TAILSCALE:
                return () -> openTailscale(url);
            case OPEN_WEB:
                return () -> open(new Intent(Intent.ACTION_VIEW, Uri.parse(url)), null);
            case OPEN_SETTINGS:
                return () -> {
                    if (activeTab == TAB_SETTINGS) {
                        scroll.scrollTo(0, 0);
                    } else {
                        selectTab(TAB_SETTINGS);
                    }
                };
            case SHOW_CHECKS:
                return () -> {
                    checksExpanded = true;
                    selectTab(TAB_SETTINGS);
                };
            case REQUEST_NOTIFICATIONS:
                return this::requestNotifications;
            case OPEN_ACCESSIBILITY:
                return () -> open(new Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS), null);
            case OPEN_NOTIFICATION_ACCESS:
                return () -> open(new Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS), null);
            case REQUEST_BATTERY:
                return this::requestBatteryExemption;
            case DISMISS_KILL_NOTICE:
                return () -> {
                    BridgeService.dismissBackgroundKillNotice(this);
                    updateUi();
                };
            case CHECK_UPDATE:
                return () -> {
                    Updater.checkNow(this);
                    updateUi();
                };
            case START_UPDATE:
                return this::startUpdate;
            case CONTINUE_UPDATE:
                return Updater::showConfirmation;
            default:
                throw new IllegalStateException("No handler for " + action.act);
        }
    }

    private int textOf(MainUi.Tone tone) {
        switch (tone) {
            case ACCENT:
                return accent;
            case AMBER:
                return caution;
            case DIM:
                return secondary;
            default:
                return ink;
        }
    }

    private void bindStep(SetupStep step, int state, boolean expanded, String title,
                          String desc, String actionLabel, boolean primary, Runnable run,
                          String subDone, String subProgress) {
        step.setTitle(title);
        step.set(state, expanded, desc, actionLabel, primary, run, subDone, subProgress);
    }

    private boolean notificationsAllowed() {
        if (Build.VERSION.SDK_INT >= 33) {
            return checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED;
        }
        NotificationManager nm = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        return nm == null || nm.areNotificationsEnabled();
    }

    private String appVersionName() {
        String v = Updater.currentVersion(this);
        return v.isEmpty() ? "0.8.1" : v;
    }

    // ---- Actions ----------------------------------------------------------

    private void requestNotifications() {
        if (Build.VERSION.SDK_INT >= 33) {
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, REQ_NOTIFICATIONS);
        } else {
            openNotificationSettings();
        }
    }

    @Override
    public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] grantResults) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults);
        if (requestCode != REQ_NOTIFICATIONS || Build.VERSION.SDK_INT < 33) return;
        boolean granted = grantResults.length > 0 && grantResults[0] == PackageManager.PERMISSION_GRANTED;
        if (!granted && !shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)) {
            openNotificationSettings();
        }
        updateUi();
    }

    private void openNotificationSettings() {
        Intent i = new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS);
        i.putExtra(Settings.EXTRA_APP_PACKAGE, getPackageName());
        open(i, new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, packageUri()));
    }

    private void requestBatteryExemption() {
        open(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, packageUri()),
                new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));
    }

    private void startUpdate() {
        if (UpdateRules.PERMISSION_MISSING.equals(Updater.blocker(this, false))) {
            updatePermissionDialog = new AlertDialog.Builder(this)
                    .setTitle(R.string.update_permission_title)
                    .setMessage(R.string.dialog_update_permission_message)
                    .setNegativeButton(R.string.action_cancel, null)
                    .setPositiveButton(R.string.action_open_settings, (d, which) -> openInstallPermission())
                    .show();
            return;
        }
        try {
            Updater.start(this);
        } catch (BridgeException e) {
            // One is running already, or the release is gone; the card says which.
        }
        updateUi();
    }

    private void openInstallPermission() {
        open(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, packageUri()),
                new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, packageUri()));
    }

    private void togglePause() {
        boolean pause = !Prefs.isPaused(this);
        BridgeService.setPaused(this, pause);
        updateUi();
        Toast.makeText(this, pause ? R.string.toast_paused : R.string.toast_resumed, Toast.LENGTH_SHORT).show();
    }

    private void renderMissingChecks(List<MainUi.MissingCheck> checks) {
        if (checks == null || checks.isEmpty()) {
            warningChecksList.setVisibility(View.GONE);
            if (!lastMissingChecksSignature.isEmpty()) {
                warningChecksList.removeAllViews();
                lastMissingChecksSignature = "";
            }
            return;
        }
        warningChecksList.setVisibility(View.VISIBLE);
        StringBuilder sig = new StringBuilder();
        for (MainUi.MissingCheck item : checks) {
            sig.append(item.id).append('|').append(item.label).append('|').append(item.actionLabel).append('\n');
        }
        String nextSig = sig.toString();
        if (nextSig.equals(lastMissingChecksSignature)) return;
        lastMissingChecksSignature = nextSig;

        warningChecksList.removeAllViews();
        for (int i = 0; i < checks.size(); i++) {
            View row = buildMissingCheckRow(checks.get(i));
            warningChecksList.addView(row, i == 0 ? new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT) : topMargin(6));
        }
    }

    private View buildMissingCheckRow(MainUi.MissingCheck item) {
        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setMinimumHeight(dp(48));
        row.setPadding(dp(12), dp(8), dp(12), dp(8));
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(9));
        bg.setColor(ground);
        bg.setStroke(dp(1), cautionBorder);
        row.setBackground(bg);

        TextView labelView = text(item.label, 14, ink, true);
        row.addView(labelView, weighted());

        TextView actionView = text(item.actionLabel, 14, accent, true);
        LinearLayout.LayoutParams alp = wrap();
        alp.leftMargin = dp(10);
        row.addView(actionView, alp);

        Runnable run = runner(item.run);
        row.setOnClickListener(v -> {
            if (run != null) run.run();
        });
        return row;
    }

    private void confirmResetTailscale() {
        askDanger(new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_reset_tailscale_title)
                .setMessage(R.string.dialog_reset_tailscale_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_reset, (dialog, which) -> {
                    boolean started = BridgeService.resetTailscaleNode(this);
                    updateUi();
                    Toast.makeText(this, started
                            ? R.string.toast_tailscale_resetting
                            : R.string.toast_tailscale_reset_failed, Toast.LENGTH_LONG).show();
                }));
    }

    private void renderClientsList(List<BridgeState.ConnectedClient> clients) {
        if (clients == null || clients.isEmpty()) {
            clientsListBox.setVisibility(View.GONE);
            if (!lastClientsSignature.isEmpty()) {
                clientsListBox.removeAllViews();
                lastClientsSignature = "";
            }
            return;
        }
        clientsListBox.setVisibility(View.VISIBLE);
        StringBuilder sig = new StringBuilder();
        for (BridgeState.ConnectedClient c : clients) {
            sig.append(c.clientId).append('|').append(c.clientName).append('|').append(c.createdAt)
                    .append('|').append(revokingClientIds.contains(c.clientId) ? '1' : '0').append('\n');
        }
        String nextSig = sig.toString();
        if (nextSig.equals(lastClientsSignature)) return;
        lastClientsSignature = nextSig;

        clientsListBox.removeAllViews();
        for (int i = 0; i < clients.size(); i++) {
            if (i > 0) {
                View sep = new View(this);
                sep.setBackgroundColor(dividerColor);
                clientsListBox.addView(sep, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, dp(1)));
            }
            BridgeState.ConnectedClient c = clients.get(i);
            clientsListBox.addView(buildClientRow(c));
        }
    }

    private View buildClientRow(BridgeState.ConnectedClient c) {
        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(0, dp(6), 0, dp(6));

        LinearLayout col = new LinearLayout(this);
        col.setOrientation(LinearLayout.VERTICAL);

        TextView nameView = text(c.clientName, 16, ink, true);
        nameView.setSingleLine(true);
        nameView.setEllipsize(TextUtils.TruncateAt.END);
        col.addView(nameView);

        String sub = formatClientMeta(c);
        TextView metaView = text(sub, 14, secondary, false);
        metaView.setMaxLines(3);
        metaView.setEllipsize(TextUtils.TruncateAt.END);
        col.addView(metaView, topMargin(2));

        row.addView(col, weighted());

        boolean revoking = revokingClientIds.contains(c.clientId);
        TextView revokeLink = inlineAction(getString(revoking ? R.string.action_revoking : R.string.action_revoke), danger, true);
        setEnabled(revokeLink, !revoking);
        revokeLink.setContentDescription(getString(R.string.action_revoke_client_desc, c.clientName));
        revokeLink.setOnClickListener(v -> confirmRevokeClient(c));
        LinearLayout.LayoutParams rlp = wrap();
        rlp.leftMargin = dp(8);
        row.addView(revokeLink, rlp);
        return row;
    }

    private String formatClientMeta(BridgeState.ConnectedClient c) {
        String id = shortClientId(c.clientId);
        if (c.createdAt <= 0L) return id;
        return getString(R.string.clients_paired_meta, formatDateTime(c.createdAt * 1000L), id);
    }

    private String formatDateTime(long unixMs) {
        Locale locale = getResources().getConfiguration().getLocales().get(0);
        String pattern = Locale.ENGLISH.getLanguage().equals(locale.getLanguage())
                ? "MMM d, HH:mm"
                : android.text.format.DateFormat.getBestDateTimePattern(locale, "MMMdHm");
        return new SimpleDateFormat(pattern, locale).format(new Date(unixMs));
    }

    private static String shortClientId(String id) {
        if (id == null) return "";
        return id.length() > 14 ? id.substring(0, 14) + "…" : id;
    }

    private void confirmRevokeClient(BridgeState.ConnectedClient c) {
        askDanger(new AlertDialog.Builder(this)
                .setTitle(getString(R.string.dialog_revoke_client_title, c.clientName))
                .setMessage(R.string.dialog_revoke_client_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_revoke, (dialog, which) -> revokeClient(c)));
    }

    private void revokeClient(BridgeState.ConnectedClient c) {
        if (!revokingClientIds.add(c.clientId)) return;
        updateUi();
        new Thread(() -> {
            String message;
            try {
                boolean revoked = ControlClient.revokeClient(this, c.clientId);
                LegacyScreenCapture.release(this);
                message = getString(revoked ? R.string.toast_client_revoked : R.string.toast_client_already_revoked,
                        c.clientName);
            } catch (Exception e) {
                message = getString(R.string.toast_revoke_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                revokingClientIds.remove(c.clientId);
                Toast.makeText(this, toast, Toast.LENGTH_LONG).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-revoke-one").start();
    }

    // ---- Protected apps -----------------------------------------------------

    private String guardAppsSummary() {
        SensitiveApps list = Prefs.sensitiveApps(this);
        int entries = list.added().size();
        if (entries == 0) return getString(R.string.guard_apps_empty);
        String summary = getString(R.string.guard_apps_count, entries);
        int exceptions = list.allowed().size();
        return exceptions == 0 ? summary : summary + " · " + getString(R.string.guard_apps_exceptions, exceptions);
    }

    /** Opens the list of apps to protect. A tap on a row counts at once; there is nothing to save. */
    private void showGuardApps() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(0, dp(8), 0, 0);
        // As tall as the screen allows from the start: neither the loading nor a short result makes it jump.
        box.setMinimumHeight(getResources().getDisplayMetrics().heightPixels);
        EditText search = field("", getString(R.string.guard_apps_search_hint),
                InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        search.setTypeface(Typeface.DEFAULT);
        search.setEnabled(false);
        LinearLayout.LayoutParams slp = fieldParams();
        slp.leftMargin = dp(24);
        slp.rightMargin = dp(24);
        slp.bottomMargin = dp(6);
        box.addView(search, slp);
        TextView message = text(getString(R.string.activity_loading), 14, secondary, false);
        message.setPadding(dp(24), dp(10), dp(24), dp(16));
        box.addView(message);
        ListView list = new ListView(this);
        list.setDivider(null);
        // A hairline where rows go on under the search field or the button.
        list.setScrollIndicators(View.SCROLL_INDICATOR_TOP | View.SCROLL_INDICATOR_BOTTOM);
        list.setVisibility(View.GONE);
        box.addView(list);

        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.guard_apps_title)
                .setView(box)
                .setPositiveButton(R.string.action_close, null)
                .create();
        // The keyboard comes up for a search, not before one is wanted.
        dialog.getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN
                | (Build.VERSION.SDK_INT >= 30 ? WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING
                        : WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE));
        dialog.show();
        if (Build.VERSION.SDK_INT >= 30) endAboveKeyboard(dialog.getWindow());
        guardAppsDialog = dialog;
        // A closed dialog must not stay behind with all the icons it read.
        dialog.setOnDismissListener(d -> {
            if (list.getAdapter() != null) ((GuardAppAdapter) list.getAdapter()).close();
            if (guardAppsDialog == d) guardAppsDialog = null;
        });
        new Thread(() -> {
            GuardAppList apps = GuardAppList.load(this);
            runOnUiThread(() -> {
                if (!dialog.isShowing()) return;
                GuardAppAdapter rows = new GuardAppAdapter(apps, list);
                list.setAdapter(rows);
                list.setOnItemClickListener((parent, v, position, id) -> {
                    GuardAppList.Row row = rows.getItem(position);
                    apps.refresh(this);
                    rows.notifyDataSetChanged();
                    if (!rows.isEnabled(position)) return;
                    switchGuardApp(row, () -> {
                        apps.keep(row);
                        rows.notifyDataSetChanged();
                    });
                });
                message.setText(R.string.guard_apps_none_found);
                Runnable find = () -> {
                    rows.show(apps.find(search.getText().toString()));
                    message.setVisibility(rows.isEmpty() ? View.VISIBLE : View.GONE);
                    list.setVisibility(rows.isEmpty() ? View.GONE : View.VISIBLE);
                };
                search.addTextChangedListener(new TextWatcher() {
                    @Override
                    public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

                    @Override
                    public void onTextChanged(CharSequence s, int start, int before, int count) {}

                    @Override
                    public void afterTextChanged(Editable s) {
                        find.run();
                    }
                });
                search.setEnabled(true);
                find.run();
            });
        }, "droidpod-guard-apps").start();
    }

    /**
     * Lets a tall dialog end where the keyboard starts. Not left to SOFT_INPUT_ADJUST_RESIZE: that makes
     * the window shorter but leaves what is in it as tall as before, with the buttons under the keyboard
     * (seen on Android 17).
     */
    @TargetApi(30)
    private static void endAboveKeyboard(Window window) {
        View decor = window.getDecorView();
        Drawable card = decor.getBackground();
        int[] shown = {0};
        decor.setOnApplyWindowInsetsListener((v, insets) -> {
            int keyboard = insets.getInsets(WindowInsets.Type.ime()).bottom;
            if (keyboard != shown[0]) {
                shown[0] = keyboard;
                window.setBackgroundDrawable(new InsetDrawable(card, 0, 0, 0, keyboard));
            }
            return v.onApplyWindowInsets(insets);
        });
    }

    private void switchGuardApp(GuardAppList.Row row, Runnable changed) {
        SensitiveApps list = Prefs.sensitiveApps(this);
        boolean on = list.has(row.entry);
        saveGuardApps(on ? list.unprotect(row.entry) : list.protect(row.entry), changed);
    }

    private void saveGuardApps(SensitiveApps list, Runnable changed) {
        Prefs.saveSensitiveApps(this, list);
        changed.run();
        updateUi();
    }

    private final class GuardAppAdapter extends ArrayAdapter<GuardAppList.Row> {
        private final GuardAppList apps;
        private final ListView list;
        /** Package -> icon, null while it is being read. Only the rows that come into view are asked for. */
        private final Map<String, Bitmap> icons = new HashMap<>();
        private final ExecutorService iconReader = new ThreadPoolExecutor(1, 1, 0L, TimeUnit.MILLISECONDS,
                new LinkedBlockingQueue<>(), r -> new Thread(r, "droidpod-guard-icons"),
                new ThreadPoolExecutor.DiscardPolicy());

        GuardAppAdapter(GuardAppList apps, ListView list) {
            super(MainActivity.this, 0, new ArrayList<>());
            this.apps = apps;
            this.list = list;
        }

        /** The dialog is gone; icons that were not read yet are not needed. */
        void close() {
            iconReader.shutdownNow();
        }

        /** Puts the icon of entry into its place, or a plain tile: with a star for a prefix, empty until the icon is read. */
        private void showIcon(TextView place, String entry) {
            boolean prefix = SensitiveApps.isPrefix(entry);
            Bitmap icon = icons.get(entry);
            place.setTag(entry);
            place.setText(prefix ? "*" : "");
            if (icon != null) {
                place.setBackground(new BitmapDrawable(getResources(), icon));
                return;
            }
            GradientDrawable tile = new GradientDrawable();
            tile.setCornerRadius(dp(8));
            tile.setColor(controlColor);
            place.setBackground(tile);
            if (prefix || icons.containsKey(entry)) return;
            icons.put(entry, null);
            iconReader.execute(() -> {
                Bitmap read = GuardAppList.icon(MainActivity.this, entry, dp(36));
                runOnUiThread(() -> {
                    icons.put(entry, read);
                    // Not notifyDataSetChanged: it would swallow a tap that is under way.
                    for (int i = 0; i < list.getChildCount(); i++) {
                        TextView shown = (TextView) ((ViewGroup) list.getChildAt(i)).getChildAt(0);
                        if (entry.equals(shown.getTag())) showIcon(shown, entry);
                    }
                });
            });
        }

        void show(List<GuardAppList.Row> rows) {
            setNotifyOnChange(false);
            clear();
            addAll(rows);
            notifyDataSetChanged();
        }

        @Override
        public boolean areAllItemsEnabled() {
            return false;
        }

        /** What is on already can always be switched off, so nobody is stuck with an entry. */
        @Override
        public boolean isEnabled(int position) {
            String entry = getItem(position).entry;
            return Prefs.sensitiveApps(MainActivity.this).has(entry) || apps.refusedFor(entry) == null;
        }

        @Override
        public View getView(int position, View reuse, ViewGroup parent) {
            LinearLayout row = (LinearLayout) reuse;
            if (row == null) {
                row = new LinearLayout(MainActivity.this);
                row.setGravity(Gravity.CENTER_VERTICAL);
                row.setPadding(dp(24), dp(10), dp(20), dp(10));
                row.setMinimumHeight(dp(56));
                TextView icon = text("", 18, secondary, true);
                icon.setGravity(Gravity.CENTER);
                icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                LinearLayout.LayoutParams ilp = new LinearLayout.LayoutParams(dp(36), dp(36));
                ilp.rightMargin = dp(14);
                row.addView(icon, ilp);
                LinearLayout col = new LinearLayout(MainActivity.this);
                col.setOrientation(LinearLayout.VERTICAL);
                col.addView(text("", 14, ink, true));
                col.addView(text("", 14, secondary, false), topMargin(2));
                row.addView(col, weighted());
                CheckBox box = new CheckBox(MainActivity.this);
                box.setButtonTintList(new ColorStateList(
                        new int[][] {{android.R.attr.state_checked}, {}}, new int[] {accent, secondary}));
                // The row takes the tap.
                box.setClickable(false);
                box.setFocusable(false);
                LinearLayout.LayoutParams blp = wrap();
                blp.leftMargin = dp(12);
                row.addView(box, blp);
            }
            GuardAppList.Row item = getItem(position);
            boolean on = Prefs.sensitiveApps(MainActivity.this).has(item.entry);
            TextView icon = (TextView) row.getChildAt(0);
            showIcon(icon, item.entry);
            LinearLayout col = (LinearLayout) row.getChildAt(1);
            ((TextView) col.getChildAt(0)).setText(item.title());
            String refusedFor = on ? null : apps.refusedFor(item.entry);
            TextView detail = (TextView) col.getChildAt(1);
            detail.setText(refusedFor != null ? getString(R.string.guard_apps_refused, refusedFor) : detail(item));
            // A long package name loses its middle; the reason a row is off is never cut.
            detail.setMaxLines(refusedFor != null ? Integer.MAX_VALUE : 1);
            detail.setEllipsize(refusedFor != null ? null : TextUtils.TruncateAt.MIDDLE);
            CheckBox check = (CheckBox) row.getChildAt(2);
            check.setChecked(on);
            // A row taken over from another app must not play that app's change.
            if (!item.entry.equals(row.getTag())) check.jumpDrawablesToCurrentState();
            row.setTag(item.entry);
            // The line that says why a row is off has to stay readable.
            boolean enabled = isEnabled(position);
            row.setEnabled(enabled);
            icon.setAlpha(enabled ? 1f : 0.4f);
            col.getChildAt(0).setAlpha(enabled ? 1f : 0.4f);
            check.setAlpha(enabled ? 1f : 0.4f);
            return row;
        }

        private String detail(GuardAppList.Row item) {
            if (item.label != null) return item.entry;
            int n = apps.installedUnder(item.entry);
            return n == 0 ? getString(R.string.guard_apps_not_installed)
                    : getResources().getQuantityString(R.plurals.guard_apps_covers, n, n);
        }
    }

    // ---- Recent activity ----------------------------------------------------

    /** Opens the activity log. It is read from tsfunnel each time, never kept in the app. */
    private void showActivity() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        // Keeps the list out of what remote clients read; see isActivityLogNode.
        box.setId(R.id.activity_log);
        TextView note = text(getString(R.string.activity_note), 14, secondary, false);
        note.setLineSpacing(dp(2), 1f);
        note.setPadding(dp(24), dp(8), dp(24), dp(10));
        box.addView(note);
        TextView message = text(getString(R.string.activity_loading), 14, ink, false);
        message.setPadding(dp(24), dp(10), dp(24), dp(16));
        box.addView(message);
        ListView list = new ListView(this);
        list.setDivider(new ColorDrawable(dividerColor));
        list.setDividerHeight(dp(1));
        list.setSelector(new ColorDrawable(Color.TRANSPARENT));
        list.setVisibility(View.GONE);
        box.addView(list);

        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.activity_title)
                .setView(box)
                .setPositiveButton(R.string.action_close, null)
                .setNegativeButton(R.string.action_clear, (d, w) -> confirmClearActivity())
                .create();
        if (Build.VERSION.SDK_INT >= 30 && Build.VERSION.SDK_INT < 33) secure(dialog.getWindow());
        dialog.show();
        activityDialog = dialog;
        Button clear = dialog.getButton(AlertDialog.BUTTON_NEGATIVE);
        clear.setEnabled(false);
        new Thread(() -> {
            List<ActivityLog.Entry> entries = null;
            try {
                entries = ControlClient.activity();
            } catch (Exception e) {
                // Told apart from an empty log below.
            }
            final List<ActivityLog.Entry> loaded = entries;
            runOnUiThread(() -> {
                if (!dialog.isShowing()) return;
                if (loaded == null || loaded.isEmpty()) {
                    message.setText(loaded == null ? R.string.toast_script_unreachable : R.string.activity_empty);
                    return;
                }
                message.setVisibility(View.GONE);
                list.setAdapter(new ActivityAdapter(loaded));
                list.setVisibility(View.VISIBLE);
                clear.setEnabled(true);
            });
        }, "droidpod-activity").start();
    }

    private final class ActivityAdapter extends ArrayAdapter<ActivityLog.Entry> {
        ActivityAdapter(List<ActivityLog.Entry> entries) {
            super(MainActivity.this, 0, entries);
        }

        @Override
        public boolean areAllItemsEnabled() {
            return false;
        }

        @Override
        public boolean isEnabled(int position) {
            return false;
        }

        @Override
        public View getView(int position, View reuse, ViewGroup parent) {
            LinearLayout row = (LinearLayout) reuse;
            if (row == null) {
                row = new LinearLayout(MainActivity.this);
                row.setOrientation(LinearLayout.VERTICAL);
                row.setPadding(dp(24), dp(10), dp(24), dp(10));
                row.addView(text("", 14, ink, true));
                TextView meta = text("", 14, secondary, false);
                meta.setLineSpacing(dp(2), 1f);
                row.addView(meta, topMargin(2));
            }
            ActivityLog.Entry e = getItem(position);
            ((TextView) row.getChildAt(0)).setText(ActivityLog.title(MainActivity.this, e));
            TextView meta = (TextView) row.getChildAt(1);
            meta.setText(ActivityLog.meta(MainActivity.this, e, formatDateTime(e.lastAt)));
            meta.setTextColor(e.isProblem() ? caution : secondary);
            return row;
        }
    }

    private void confirmClearActivity() {
        activityDialog = askDanger(new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_clear_activity_title)
                .setMessage(R.string.dialog_clear_activity_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_clear, (dialog, which) -> clearActivity()));
    }

    private void clearActivity() {
        new Thread(() -> {
            int message;
            try {
                ControlClient.clearActivity();
                message = R.string.toast_activity_cleared;
            } catch (Exception e) {
                message = R.string.toast_activity_clear_failed;
            }
            final int toast = message;
            runOnUiThread(() -> {
                Toast.makeText(getApplicationContext(), toast, Toast.LENGTH_LONG).show();
                if (!isDestroyed()) updateUi();
            });
        }, "droidpod-activity-clear").start();
    }

    // ---- Scripts ------------------------------------------------------------

    private static final String[] SCRIPT_POLICIES = {"off", "saved_only", "run_approve_save", "full"};

    private LinearLayout buildScriptsCard() {
        LinearLayout card = card();
        LinearLayout header = new LinearLayout(this);
        header.setGravity(Gravity.CENTER_VERTICAL);
        if (compactWidth()) header.setOrientation(LinearLayout.VERTICAL);
        header.addView(heading(R.string.settings_scripts_title, 19), compactWidth() ? wrap() : weighted());
        scriptsBadge = text("", 14, secondary, true);
        header.addView(scriptsBadge, wrap());
        card.addView(header);

        TextView desc = text(getString(R.string.settings_scripts_desc), 14, secondary, false);
        desc.setLineSpacing(dp(2), 1f);
        card.addView(desc, topMargin(4));

        scriptPolicyDetail = text("", 14, secondary, false);
        scriptPolicyChange = inlineAction(getString(R.string.action_change), accent, true);
        scriptPolicyChange.setOnClickListener(v -> chooseScriptPolicy());
        card.addView(settingRow(getString(R.string.settings_scripts_policy_label), scriptPolicyDetail,
                scriptPolicyChange), topMargin(10));
        scriptPolicyHint = text("", 14, hintColor, false);
        scriptPolicyHint.setLineSpacing(dp(2), 1f);
        card.addView(scriptPolicyHint, topMargin(2));

        scriptTempBox = new LinearLayout(this);
        scriptTempBox.setGravity(Gravity.CENTER_VERTICAL);
        scriptTempBox.setPadding(dp(12), dp(4), dp(8), dp(4));
        GradientDrawable tbg = new GradientDrawable();
        tbg.setCornerRadius(dp(10));
        tbg.setColor(cautionFill);
        tbg.setStroke(dp(1), cautionBorder);
        scriptTempBox.setBackground(tbg);
        scriptTempText = text("", 14, caution, true);
        scriptTempBox.addView(scriptTempText, weighted());
        TextView endNow = inlineAction(getString(R.string.action_end_now), caution, true);
        endNow.setOnClickListener(v -> setScriptPolicy(null, true));
        scriptTempBox.addView(endNow, wrap());
        scriptTempBox.setVisibility(View.GONE);
        card.addView(scriptTempBox, topMargin(10));

        scriptsEmpty = text(getString(R.string.scripts_empty), 14, hintColor, false);
        card.addView(scriptsEmpty, topMargin(12));

        scriptsListBox = new LinearLayout(this);
        scriptsListBox.setOrientation(LinearLayout.VERTICAL);
        GradientDrawable lbg = new GradientDrawable();
        lbg.setCornerRadius(dp(10));
        lbg.setColor(ground);
        lbg.setStroke(dp(1), dividerColor);
        scriptsListBox.setBackground(lbg);
        scriptsListBox.setVisibility(View.GONE);
        card.addView(scriptsListBox, topMargin(12));
        return card;
    }

    private String scriptPolicyLabel(String policy) {
        switch (policy == null ? "" : policy) {
            case "off":
                return getString(R.string.script_policy_off);
            case "saved_only":
                return getString(R.string.script_policy_saved_only);
            case "run_approve_save":
                return getString(R.string.script_policy_run_approve_save);
            case "full":
                return getString(R.string.script_policy_full);
            default:
                return getString(R.string.script_policy_unknown);
        }
    }

    private String scriptPolicyHintText(String policy) {
        switch (policy == null ? "" : policy) {
            case "off":
                return getString(R.string.script_policy_off_hint);
            case "saved_only":
                return getString(R.string.script_policy_saved_only_hint);
            case "run_approve_save":
                return getString(R.string.script_policy_run_approve_save_hint);
            case "full":
                return getString(R.string.script_policy_full_hint);
            default:
                return "";
        }
    }

    /** Shows the script policy and the saved scripts as tsfunnel last reported them. */
    private void renderScripts(BridgeState st) {
        if (scriptsBadge == null) return;
        boolean known = !st.scriptPolicy.isEmpty();
        long now = System.currentTimeMillis();
        boolean temp = known && st.tempPolicyUntil > now && !st.effectiveScriptPolicy.equals(st.scriptPolicy);
        String effective = known ? st.effectiveScriptPolicy : "";
        setText(scriptsBadge, known ? scriptPolicyLabel(effective) : "");
        scriptsBadge.setTextColor("full".equals(effective) ? caution : "off".equals(effective) ? secondary : accent);
        setText(scriptPolicyDetail, scriptPolicyLabel(st.scriptPolicy));
        setText(scriptPolicyHint, scriptPolicyHintText(st.scriptPolicy));
        setEnabled(scriptPolicyChange, known);
        scriptTempBox.setVisibility(temp ? View.VISIBLE : View.GONE);
        if (temp) {
            String until = android.text.format.DateFormat.getTimeFormat(this).format(new Date(st.tempPolicyUntil));
            setText(scriptTempText, getString(R.string.scripts_temp_banner, until));
        }

        List<BridgeState.SavedScript> scripts = st.savedScripts;
        scriptsEmpty.setVisibility(known && scripts.isEmpty() ? View.VISIBLE : View.GONE);
        scriptsListBox.setVisibility(scripts.isEmpty() ? View.GONE : View.VISIBLE);
        StringBuilder sig = new StringBuilder();
        for (BridgeState.SavedScript sc : scripts) {
            sig.append(sc.name).append('|').append(sc.description).append('|').append(sc.approved)
                    .append('|').append(sc.enabled).append('|').append(sc.runCount).append('\n');
        }
        String nextSig = sig.toString();
        if (nextSig.equals(lastScriptsSignature)) return;
        lastScriptsSignature = nextSig;
        scriptsListBox.removeAllViews();
        for (int i = 0; i < scripts.size(); i++) {
            if (i > 0) {
                View sep = new View(this);
                sep.setBackgroundColor(dividerColor);
                scriptsListBox.addView(sep, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(1)));
            }
            scriptsListBox.addView(buildScriptRow(scripts.get(i)));
        }
    }

    private String scriptMeta(BridgeState.SavedScript sc) {
        StringBuilder meta = new StringBuilder();
        meta.append(getString(sc.approved ? R.string.script_meta_approved : R.string.script_meta_not_approved));
        if (!sc.enabled) meta.append(" · ").append(getString(R.string.script_meta_disabled));
        meta.append(" · ").append(getString(R.string.script_meta_runs, (int) Math.min(Integer.MAX_VALUE, sc.runCount)));
        if (!sc.createdBy.isEmpty()) meta.append(" · ").append(getString(R.string.script_meta_by, sc.createdBy));
        return meta.toString();
    }

    private View buildScriptRow(BridgeState.SavedScript sc) {
        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.VERTICAL);
        row.setPadding(dp(12), dp(10), dp(12), dp(10));
        TextView name = text(sc.name, 14, sc.enabled ? ink : secondary, true);
        name.setSingleLine(true);
        name.setEllipsize(TextUtils.TruncateAt.END);
        row.addView(name);
        if (!sc.description.isEmpty()) {
            TextView d = text(sc.description, 14, secondary, false);
            d.setMaxLines(2);
            d.setEllipsize(TextUtils.TruncateAt.END);
            row.addView(d, topMargin(2));
        }
        TextView meta = text(scriptMeta(sc), 12, sc.approved ? accent : caution, false);
        meta.setSingleLine(true);
        meta.setEllipsize(TextUtils.TruncateAt.END);
        row.addView(meta, topMargin(2));
        row.setClickable(true);
        row.setContentDescription(sc.name + ". " + scriptMeta(sc));
        row.setOnClickListener(v -> showScript(sc));
        return row;
    }

    private void chooseScriptPolicy() {
        String current = BridgeState.get().scriptPolicy;
        String[] labels = new String[SCRIPT_POLICIES.length];
        int checked = -1;
        for (int i = 0; i < SCRIPT_POLICIES.length; i++) {
            labels[i] = scriptPolicyLabel(SCRIPT_POLICIES[i]);
            if (SCRIPT_POLICIES[i].equals(current)) checked = i;
        }
        new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_script_policy_title)
                .setSingleChoiceItems(labels, checked, (dialog, which) -> {
                    dialog.dismiss();
                    String chosen = SCRIPT_POLICIES[which];
                    if (chosen.equals(current)) return;
                    if ("full".equals(chosen)) {
                        new AlertDialog.Builder(this)
                                .setTitle(R.string.dialog_script_full_title)
                                .setMessage(R.string.dialog_script_full_message)
                                .setNegativeButton(R.string.action_cancel, null)
                                .setPositiveButton(R.string.action_allow, (d2, w2) -> setScriptPolicy(chosen, false))
                                .show();
                    } else {
                        setScriptPolicy(chosen, false);
                    }
                })
                .setNegativeButton(R.string.action_cancel, null)
                .show();
    }

    /** Sets the policy (null keeps it) and/or ends a temporary elevation, off the main thread. */
    private void setScriptPolicy(String policy, boolean clearTemp) {
        new Thread(() -> {
            String message;
            try {
                ControlClient.setScriptPolicy(policy, clearTemp);
                message = policy != null
                        ? getString(R.string.toast_script_policy_set, scriptPolicyLabel(policy))
                        : getString(R.string.toast_script_temp_ended);
            } catch (Exception e) {
                message = getString(R.string.toast_script_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_SHORT).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-script-policy").start();
    }

    /**
     * The script's code, read on the phone, with its switches. Every switch
     * carries the hash of the code shown, so a script an agent replaced in the
     * meantime is never approved, enabled or deleted unseen; Approve stays off
     * until the code is on screen.
     */
    private void showScript(BridgeState.SavedScript sc) {
        ScrollView box = new ScrollView(this);
        TextView code = text(getString(R.string.script_loading_code), 14, ink, false);
        code.setTypeface(Typeface.MONOSPACE);
        code.setPadding(dp(20), dp(8), dp(20), dp(8));
        box.addView(code);
        // The hash of the code on screen; until it loads, the one in the list.
        final String[] shownHash = {sc.codeHash};
        boolean confirmRisk = !sc.enabled && ("kakao_send".equals(sc.name) || "kakao_read".equals(sc.name));
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(sc.name)
                .setView(box)
                .setPositiveButton(sc.approved ? R.string.action_withdraw_approval : R.string.action_approve,
                        (d, w) -> updateScript(sc, shownHash[0], !sc.approved, null))
                .setNeutralButton(sc.enabled ? R.string.action_disable : R.string.action_enable,
                        (d, w) -> {
                            if (confirmRisk) confirmKakaoEnable(sc, shownHash[0]);
                            else updateScript(sc, shownHash[0], null, !sc.enabled);
                        })
                .setNegativeButton(R.string.action_delete, (d, w) -> confirmDeleteScript(sc, shownHash[0]))
                .show();
        android.widget.Button approve = dialog.getButton(AlertDialog.BUTTON_POSITIVE);
        if (!sc.approved && approve != null) approve.setEnabled(false);
        Button enable = dialog.getButton(AlertDialog.BUTTON_NEUTRAL);
        if (confirmRisk) {
            enable.setEnabled(false);
            enable.setFilterTouchesWhenObscured(true);
        }
        new Thread(() -> {
            String text;
            String hash = "";
            try {
                ControlClient.ScriptCode c = ControlClient.scriptCode(sc.name);
                text = c.code;
                hash = c.hash;
            } catch (Exception e) {
                text = getString(R.string.toast_script_unreachable);
            }
            final String shown = text;
            final String loadedHash = hash;
            runOnUiThread(() -> {
                if (!dialog.isShowing()) return;
                code.setText(shown);
                if (!loadedHash.isEmpty()) {
                    shownHash[0] = loadedHash;
                    if (approve != null) approve.setEnabled(true);
                    if (confirmRisk) enable.setEnabled(true);
                }
            });
        }, "droidpod-script-code").start();
    }

    private void confirmKakaoEnable(BridgeState.SavedScript sc, String codeHash) {
        AlertDialog warning = askDanger(new AlertDialog.Builder(this)
                .setTitle(sc.name)
                .setMessage(R.string.kakao_risk_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_enable, (d, w) -> updateScript(sc, codeHash, null, true)));
        warning.getButton(AlertDialog.BUTTON_POSITIVE).setFilterTouchesWhenObscured(true);
    }

    private void updateScript(BridgeState.SavedScript sc, String codeHash, Boolean approved, Boolean enabled) {
        new Thread(() -> {
            int failure;
            try {
                ControlClient.updateScript(sc.name, codeHash, approved, enabled);
                failure = 0;
            } catch (ControlClient.ScriptChangedException e) {
                failure = R.string.toast_script_changed;
            } catch (Exception e) {
                failure = R.string.toast_script_unreachable;
            }
            final int message = failure;
            runOnUiThread(() -> {
                if (message != 0) Toast.makeText(this, message, Toast.LENGTH_LONG).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-script-update").start();
    }

    private void confirmDeleteScript(BridgeState.SavedScript sc, String codeHash) {
        askDanger(new AlertDialog.Builder(this)
                .setTitle(getString(R.string.dialog_delete_script_title, sc.name))
                .setMessage(R.string.dialog_delete_script_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_delete, (d, w) -> deleteScript(sc, codeHash)));
    }

    private void deleteScript(BridgeState.SavedScript sc, String codeHash) {
        new Thread(() -> {
            String message;
            try {
                ControlClient.deleteScript(sc.name, codeHash);
                message = getString(R.string.toast_script_deleted, sc.name);
            } catch (ControlClient.ScriptChangedException e) {
                message = getString(R.string.toast_script_changed);
            } catch (Exception e) {
                message = getString(R.string.toast_script_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_SHORT).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-script-delete").start();
    }

    private AlertDialog phoneApprovalDialog;
    private String phoneApprovalRef = "";

    /**
     * Shows a consent waiting for the owner's tap: three numbers, one of which
     * the browser shows. It lives in SecondPhone's own window, which the
     * accessibility service refuses to tap for a remote AI, and no window drawn
     * over it can pass a tap on. Approving closes the pairing window.
     */
    private void showPhoneApproval() {
        BridgeState.PhoneApproval p = BridgeState.get().phoneApproval;
        if (p == null || !p.ref.equals(phoneApprovalRef)) {
            if (phoneApprovalDialog != null) {
                phoneApprovalDialog.dismiss();
                phoneApprovalDialog = null;
            }
            phoneApprovalRef = "";
        }
        if (p == null || phoneApprovalDialog != null || isFinishing()) return;
        phoneApprovalRef = p.ref;
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(dp(24), dp(8), dp(24), 0);
        String name = p.clientName.isEmpty() ? getString(R.string.phone_approval_unknown_client) : p.clientName;
        box.addView(text(getString(R.string.phone_approval_message, name, p.returnsTo,
                p.scope.contains("phone:control") ? getString(R.string.phone_approval_scope_control)
                        : getString(R.string.phone_approval_scope_read)), 15, ink, false));
        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.HORIZONTAL);
        final AlertDialog[] holder = new AlertDialog[1];
        for (String choice : p.choices) {
            Button b = button(choice, false);
            b.setTextSize(26);
            b.setFilterTouchesWhenObscured(true);
            b.setOnClickListener(v -> answerPhoneApproval(holder[0], p.ref, choice));
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, dp(72), 1f);
            lp.setMargins(dp(4), dp(16), dp(4), 0);
            row.addView(b, lp);
        }
        box.addView(row);
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.phone_approval_title)
                .setView(box)
                .setCancelable(false)
                .setNegativeButton(R.string.action_decline, (d, which) -> answerPhoneApproval(null, p.ref, ""))
                .create();
        holder[0] = dialog;
        if (dialog.getWindow() != null) secure(dialog.getWindow());
        dialog.setOnDismissListener(d -> {
            if (phoneApprovalDialog == d) phoneApprovalDialog = null;
        });
        dialog.show();
        if (dialog.getWindow() != null) dialog.getWindow().getDecorView().setFilterTouchesWhenObscured(true);
        Button decline = dialog.getButton(AlertDialog.BUTTON_NEGATIVE);
        if (decline != null) decline.setFilterTouchesWhenObscured(true);
        phoneApprovalDialog = dialog;
    }

    private void answerPhoneApproval(AlertDialog dialog, String ref, String pick) {
        if (dialog != null) dialog.dismiss();
        new Thread(() -> {
            String message;
            try {
                boolean approved = ControlClient.decidePhoneApproval(ref, pick);
                if (approved) Prefs.closePairing(this);
                message = getString(approved ? R.string.toast_phone_approved
                        : pick.isEmpty() ? R.string.toast_phone_declined : R.string.toast_phone_wrong_number);
            } catch (Exception e) {
                message = getString(R.string.toast_phone_approval_gone);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_LONG).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-phone-approval").start();
    }

    private void unlockPairing() {
        setEnabled(pairingUnlockLink, false);
        new Thread(() -> {
            String message;
            try {
                Prefs.closePairing(this);
                ControlClient.unlockPairing();
                message = getString(R.string.toast_pairing_unlocked);
            } catch (Exception e) {
                message = getString(R.string.toast_pairing_unlock_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_LONG).show();
                setEnabled(pairingUnlockLink, true);
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-pairing-unlock").start();
    }

    private void confirmRevokeAll() {
        askDanger(new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_revoke_all_title)
                .setMessage(R.string.dialog_revoke_all_message)
                .setNegativeButton(R.string.action_cancel, null)
                .setPositiveButton(R.string.action_revoke_all, (dialog, which) -> revokeAll()));
    }

    private void revokeAll() {
        setEnabled(revokeButton, false);
        new Thread(() -> {
            String message;
            try {
                int revoked = ControlClient.revokeAll(this);
                LegacyScreenCapture.release(this);
                message = getResources().getQuantityString(R.plurals.toast_revoked_all, revoked, revoked);
            } catch (Exception e) {
                message = getString(R.string.toast_revoke_unreachable);
            }
            final String toast = message;
            runOnUiThread(() -> {
                Toast.makeText(this, toast, Toast.LENGTH_LONG).show();
                ControlClient.pollControl(this);
                updateUi();
            });
        }, "droidpod-revoke").start();
    }

    private void saveHostname() {
        String host = SetupExtras.cleanHostname(hostInput.getText().toString());
        if (host.isEmpty()) {
            Toast.makeText(this, R.string.toast_hostname_invalid, Toast.LENGTH_SHORT).show();
            return;
        }
        hostInput.setText(host);
        hostInput.clearFocus();
        Intent svc = new Intent(this, BridgeService.class);
        svc.putExtra(Prefs.KEY_HOSTNAME, host);
        svc.putExtra(BridgeService.EXTRA_FORCE_RESTART, true);
        startForegroundService(svc);
        Toast.makeText(this, getString(R.string.toast_hostname_restarting, host), Toast.LENGTH_SHORT).show();
    }

    private void switchMode(String mode) {
        if (mode.equals(Prefs.networkMode(this))) return;
        BridgeService.setNetworkMode(this, mode);
        updateUi();
        Toast.makeText(this, Prefs.MODE_TAILNET.equals(mode)
                ? R.string.toast_mode_tailnet
                : R.string.toast_mode_funnel, Toast.LENGTH_SHORT).show();
    }

    /** Stores what the webhook fields hold. Returns false, with a toast, when the URL cannot be used. */
    private boolean saveWebhook(boolean announce) {
        String url = webhookUrlInput.getText().toString().trim();
        String secret = webhookSecretInput.getText().toString().trim();
        String packages = webhookPackagesInput.getText().toString().trim();
        if (!url.isEmpty() && !Prefs.looksLikeWebhookUrl(url)) {
            Toast.makeText(this, R.string.toast_webhook_url_invalid, Toast.LENGTH_SHORT).show();
            return false;
        }
        Prefs.saveWebhook(this, url, secret, packages);
        webhookUrlInput.setText(url);
        webhookSecretInput.setText(secret);
        webhookPackagesInput.setText(Prefs.webhookPackages(this));
        for (EditText e : new EditText[] {webhookUrlInput, webhookSecretInput, webhookPackagesInput}) {
            e.clearFocus();
        }
        if (announce) {
            Toast.makeText(this, url.isEmpty() ? R.string.toast_webhook_off : R.string.toast_webhook_saved,
                    Toast.LENGTH_SHORT).show();
        }
        updateUi();
        return true;
    }

    /** Saves the fields first, so the test always exercises what is on screen. */
    private void sendTestWebhook() {
        if (webhookTesting || !saveWebhook(false)) return;
        if (Prefs.webhookUrl(this).isEmpty()) {
            Toast.makeText(this, R.string.toast_webhook_add_url_first, Toast.LENGTH_SHORT).show();
            return;
        }
        webhookTesting = true;
        updateUi();
        new Thread(() -> {
            Webhooks.sendTestWebhook(this);
            runOnUiThread(() -> {
                webhookTesting = false;
                updateUi();
            });
        }, "droidpod-webhook-test").start();
    }

    private void bindPrompt(Button button, String prompt) {
        button.setVisibility(prompt == null ? View.GONE : View.VISIBLE);
        button.setOnClickListener(prompt == null ? null : v -> copy(getString(R.string.clipboard_agent_prompt), prompt, false));
    }

    private void copy(String what, String value, boolean sensitive) {
        ClipboardManager cm = (ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
        if (cm == null || value == null || value.isEmpty()) return;
        ClipData clip = ClipData.newPlainText(what, value);
        if (sensitive && Build.VERSION.SDK_INT >= 33) {
            PersistableBundle extras = new PersistableBundle();
            extras.putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true);
            clip.getDescription().setExtras(extras);
        }
        cm.setPrimaryClip(clip);
        if (Build.VERSION.SDK_INT < 33) {
            Toast.makeText(this, getString(R.string.toast_copied, what), Toast.LENGTH_SHORT).show();
        }
    }

    /** Opens a sign-in or help link, and only one that is on tailscale.com over https. */
    private void openTailscale(String url) {
        if (!SafeUrls.isTailscale(url)) {
            Toast.makeText(this, R.string.toast_not_tailscale_link, Toast.LENGTH_SHORT).show();
            return;
        }
        open(new Intent(Intent.ACTION_VIEW, Uri.parse(url)), null);
    }

    private void open(Intent intent, Intent fallback) {
        try {
            startActivity(intent);
        } catch (RuntimeException e) {
            if (fallback != null) {
                open(fallback, null);
            } else {
                Toast.makeText(this, R.string.toast_cannot_open_screen, Toast.LENGTH_SHORT).show();
            }
        }
    }

    private Uri packageUri() {
        return Uri.parse("package:" + getPackageName());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        handleIncomingIntent(intent);
    }

    /**
     * Tailscale settings can arrive as extras on the intent that opens the
     * app, which is how adb provisions a device. This is the launcher
     * activity, so any other app on the phone can send the same intent: the
     * settings are only offered here, and applied when the user confirms.
     */
    private void handleIncomingIntent(Intent intent) {
        if (intent == null) return;
        String rawHost = intent.getStringExtra(Prefs.KEY_HOSTNAME);
        String rawKey = intent.getStringExtra(Prefs.KEY_AUTHKEY);
        if (rawHost == null && rawKey == null) return;
        // Offer them once: not again when the activity is rebuilt.
        intent.removeExtra(Prefs.KEY_HOSTNAME);
        intent.removeExtra(Prefs.KEY_AUTHKEY);
        if (Prefs.MODE_RELAY.equals(Prefs.networkMode(this))) return;

        String host = SetupExtras.cleanHostname(rawHost);
        String key = rawKey == null ? "" : rawKey.trim();
        if (!key.isEmpty() && !SetupExtras.isAuthKey(key)) {
            Toast.makeText(this, R.string.toast_ignored_bad_authkey, Toast.LENGTH_LONG).show();
            key = "";
        }
        SharedPreferences sp = getSharedPreferences(Prefs.PREFS, MODE_PRIVATE);
        boolean newHost = !host.isEmpty()
                && !host.equals(sp.getString(Prefs.KEY_HOSTNAME, Prefs.DEFAULT_HOSTNAME));
        if (!newHost && key.isEmpty()) return;
        if (pendingSetupDialog != null) pendingSetupDialog.dismiss();

        StringBuilder message = new StringBuilder(getString(R.string.dialog_incoming_intro)).append("\n");
        if (newHost) message.append("\n").append(getString(R.string.dialog_incoming_hostname, host));
        if (!key.isEmpty()) {
            message.append("\n").append(getString(R.string.dialog_incoming_authkey));
        }
        message.append("\n\n").append(getString(R.string.dialog_incoming_footer));
        final String applyHost = newHost ? host : null;
        final String applyKey = key.isEmpty() ? null : key;
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.dialog_incoming_title)
                .setMessage(message.toString())
                .setCancelable(false)
                .setNegativeButton(R.string.action_ignore, null)
                .setPositiveButton(R.string.action_apply, (d, which) -> {
                    if (applyHost != null && hostInput != null) hostInput.setText(applyHost);
                    BridgeService.start(this, applyHost, applyKey);
                })
                .create();
        dialog.setOnDismissListener(d -> {
            if (pendingSetupDialog == d) pendingSetupDialog = null;
        });
        dialog.show();
        // A window drawn over the dialog must not be able to pass a tap on to it.
        if (dialog.getWindow() != null) dialog.getWindow().getDecorView().setFilterTouchesWhenObscured(true);
        for (int which : new int[] {AlertDialog.BUTTON_POSITIVE, AlertDialog.BUTTON_NEGATIVE}) {
            Button b = dialog.getButton(which);
            if (b != null) b.setFilterTouchesWhenObscured(true);
        }
        pendingSetupDialog = dialog;
    }

    private void requestLegacyScreenshotConsent() {
        if (!LegacyScreenCapture.isLegacy() || LegacyScreenCapture.ready()) return;
        MediaProjectionManager mgr =
                (MediaProjectionManager) getSystemService(Context.MEDIA_PROJECTION_SERVICE);
        if (mgr == null) return;
        long gen = LegacyScreenCapture.beginConsent();
        legacyConsentGen = gen;
        // The system dialog must not have the agent overlay drawn over it.
        PhoneAccessibilityService.hideOverlayNow();
        updateUi();
        try {
            startActivityForResult(mgr.createScreenCaptureIntent(), REQ_LEGACY_SCREENSHOT);
        } catch (Exception e) {
            // The dialog never showed; pending must not stick.
            LegacyScreenCapture.cancelConsent(gen);
            updateUi();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode != REQ_LEGACY_SCREENSHOT) return;
        // Starting the capture service can take a moment; keep it off the UI thread.
        new Thread(() -> {
            boolean ok = LegacyScreenCapture.onConsentResult(this, resultCode, data);
            runOnUiThread(() -> {
                Toast.makeText(this, ok ? R.string.toast_legacy_screenshot_on
                        : R.string.toast_legacy_screenshot_off, Toast.LENGTH_LONG).show();
                updateUi();
            });
        }, "droidpod-legacy-consent").start();
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (!BridgeState.get().serviceRunning) BridgeService.ensureStarted(this);
        BridgeService.refreshPowerAndDataState(this);
        BridgeService.refreshAlertNotification(this);
        noteOpened();
        handler.post(refresher);
    }

    /** With the hub window on, opening SecondPhone starts an hour of hub calls. */
    private void noteOpened() {
        if (Prefs.hubWindowEnabled(this)) ControlClient.setHubWindow(true, true);
    }

    @Override
    protected void onPause() {
        super.onPause();
        handler.removeCallbacks(refresher);
    }

    // ---- View helpers -----------------------------------------------------

    /** Progressive setup row: aligned vertical rail across completed rows and active card. */
    private final class SetupStep {
        final LinearLayout view;
        final TextView icon;
        final TextView titleView;
        final TextView desc;
        final LinearLayout progressBox;
        final LinearLayout subDoneRow;
        final TextView subDoneText;
        final LinearLayout subWaitRow;
        final TextView subWaitText;
        final Button action;
        private Runnable onAction;
        private int shownState = -1;
        private boolean shownExpanded = false;

        SetupStep(int index, String title, Runnable onHeaderTap) {
            view = new LinearLayout(MainActivity.this);
            view.setOrientation(LinearLayout.VERTICAL);

            LinearLayout header = new LinearLayout(MainActivity.this);
            header.setOrientation(LinearLayout.HORIZONTAL);
            header.setGravity(Gravity.CENTER_VERTICAL);
            header.setMinimumHeight(dp(48));

            icon = new TextView(MainActivity.this);
            icon.setGravity(Gravity.CENTER);
            icon.setTextSize(11);
            icon.setTypeface(Typeface.DEFAULT_BOLD);
            icon.setIncludeFontPadding(false);
            LinearLayout.LayoutParams ilp = new LinearLayout.LayoutParams(dp(22), dp(22));
            ilp.rightMargin = dp(12);
            header.addView(icon, ilp);

            titleView = text(index + ". " + title, 16, ink, true);
            header.addView(titleView, weighted());
            view.addView(header);

            desc = text("", 14, secondary, false);
            desc.setLineSpacing(dp(2), 1f);
            LinearLayout.LayoutParams dlp = topMargin(8);
            dlp.leftMargin = dp(34);
            view.addView(desc, dlp);

            // Multi-stage progress block (used while connecting / issuing ACME TLS certificate).
            progressBox = new LinearLayout(MainActivity.this);
            progressBox.setOrientation(LinearLayout.VERTICAL);
            LinearLayout.LayoutParams plp = topMargin(10);
            plp.leftMargin = dp(34);
            view.addView(progressBox, plp);

            subDoneRow = new LinearLayout(MainActivity.this);
            subDoneRow.setOrientation(LinearLayout.HORIZONTAL);
            subDoneRow.setGravity(Gravity.CENTER_VERTICAL);
            TextView check = new TextView(MainActivity.this);
            check.setText("✓");
            check.setTextSize(12);
            check.setTextColor(accent);
            check.setTypeface(Typeface.DEFAULT_BOLD);
            LinearLayout.LayoutParams clp = wrap();
            clp.rightMargin = dp(8);
            subDoneRow.addView(check, clp);
            subDoneText = text("", 14, ink, true);
            subDoneRow.addView(subDoneText, weighted());
            progressBox.addView(subDoneRow);

            subWaitRow = new LinearLayout(MainActivity.this);
            subWaitRow.setOrientation(LinearLayout.HORIZONTAL);
            subWaitRow.setGravity(Gravity.CENTER_VERTICAL);
            ProgressBar spin = makeSpinner(accent);
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(dp(15), dp(15));
            slp.rightMargin = dp(8);
            subWaitRow.addView(spin, slp);
            subWaitText = text("", 14, secondary, false);
            subWaitText.setLineSpacing(dp(2), 1f);
            subWaitRow.addView(subWaitText, weighted());
            progressBox.addView(subWaitRow, topMargin(6));

            action = button("", true);
            action.setPadding(dp(12), dp(10), dp(12), dp(10));
            action.setOnClickListener(v -> {
                if (onAction != null) onAction.run();
            });
            LinearLayout.LayoutParams alp = topMargin(16);
            view.addView(action, alp);

            if (onHeaderTap != null) {
                header.setBackground(ripple(Color.TRANSPARENT, 14));
                header.setOnClickListener(v -> onHeaderTap.run());
            }
        }

        void setTitle(String title) {
            setText(titleView, title);
        }

        void set(int state, boolean expanded, String description, String actionLabel, boolean primary,
                 Runnable run, String subDone, String subProgress) {
            boolean showDetail = expanded && state != DONE;
            if (state != shownState || showDetail != shownExpanded) {
                shownState = state;
                shownExpanded = showDetail;

                GradientDrawable cardBg = new GradientDrawable();
                cardBg.setCornerRadius(dp(22));
                if (showDetail) {
                    cardBg.setColor(view.getParent() == checksListBox ? ground : surface);
                    view.setPadding(dp(16), dp(14), dp(16), dp(16));
                } else {
                    cardBg.setColor(Color.TRANSPARENT);
                    // Keep the exact same horizontal inset as active cards so all 5 icons share one vertical axis.
                    view.setPadding(dp(16), dp(6), dp(16), dp(6));
                }
                view.setBackground(cardBg);

                GradientDrawable ibg = new GradientDrawable();
                ibg.setShape(GradientDrawable.OVAL);
                if (state == DONE) {
                    ibg.setColor(primaryFill);
                    icon.setText("✓");
                    icon.setTextColor(Color.WHITE);
                    titleView.setTextColor(secondary);
                } else if (showDetail) {
                    ibg.setColor(Color.TRANSPARENT);
                    ibg.setStroke(dp(2), accent);
                    icon.setText("");
                    titleView.setTextColor(ink);
                } else {
                    ibg.setColor(Color.TRANSPARENT);
                    ibg.setStroke(dp(1.5f), outline);
                    icon.setText("");
                    titleView.setTextColor(secondary);
                }
                icon.setBackground(ibg);
            }

            boolean showDesc = showDetail && description != null;
            desc.setVisibility(showDesc ? View.VISIBLE : View.GONE);
            if (showDesc) setText(desc, description);

            boolean showProgress = showDetail && (subDone != null || subProgress != null);
            progressBox.setVisibility(showProgress ? View.VISIBLE : View.GONE);
            if (showProgress) {
                boolean hasDone = subDone != null;
                subDoneRow.setVisibility(hasDone ? View.VISIBLE : View.GONE);
                if (hasDone) setText(subDoneText, subDone);
                boolean hasWait = subProgress != null;
                subWaitRow.setVisibility(hasWait ? View.VISIBLE : View.GONE);
                if (hasWait) {
                    setText(subWaitText, subProgress);
                    ((LinearLayout.LayoutParams) subWaitRow.getLayoutParams()).topMargin = hasDone ? dp(6) : 0;
                }
            }

            boolean showAction = showDetail && state == TODO && actionLabel != null;
            action.setVisibility(showAction ? View.VISIBLE : View.GONE);
            if (showAction) {
                setText(action, actionLabel);
                styleButton(action, primary);
            }
            onAction = run;
        }
    }

    private ProgressBar makeSpinner(int tintColor) {
        ProgressBar pb = new ProgressBar(this, null, android.R.attr.progressBarStyleSmall);
        pb.setIndeterminate(true);
        pb.setIndeterminateTintList(ColorStateList.valueOf(tintColor));
        return pb;
    }

    private void styleStatus(MainUi ui) {
        if (shownStatus == ui.status) return;
        shownStatus = ui.status;
        int fill = surface;
        int color = ink;
        int mark = R.drawable.ic_offline;
        boolean loading = false;
        switch (ui.status) {
            case CONNECTED:
                fill = activeFill;
                color = accent;
                mark = R.drawable.ic_connected;
                break;
            case PAUSED:
                fill = cautionFill;
                color = caution;
                mark = R.drawable.ic_paused;
                break;
            case OFFLINE:
                fill = offlineFill;
                break;
            case ATTENTION:
            case RETRYING:
                fill = cautionFill;
                color = caution;
                loading = ui.status == MainUi.Status.RETRYING;
                break;
            case WAITING:
                loading = true;
                break;
        }
        statusBanner.setBackground(rounded(fill, 24));
        statusTitle.setTextColor(color);
        statusSpinner.setVisibility(loading ? View.VISIBLE : View.GONE);
        statusSymbol.setVisibility(loading ? View.GONE : View.VISIBLE);
        if (loading) {
            statusSpinner.setIndeterminateTintList(ColorStateList.valueOf(color));
        } else {
            statusSymbol.setImageResource(mark);
            statusSymbol.setColorFilter(color);
        }
    }

    private TextView modeSegment(String label) {
        TextView t = new TextView(this);
        t.setText(label);
        t.setTextSize(14);
        t.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        t.setGravity(Gravity.CENTER);
        t.setMinHeight(dp(48));
        t.setPadding(dp(10), dp(10), dp(10), dp(10));
        return t;
    }

    private void styleModeSegment(TextView seg, boolean active) {
        Object cur = seg.getTag();
        if (cur != null && (Boolean) cur == active) return;
        seg.setTag(active);
        seg.setBackground(ripple(active ? primaryFill : Color.TRANSPARENT, 12));
        seg.setSelected(active);
        seg.setTextColor(active ? Color.WHITE : secondary);
    }

    private TextView fieldAction(int subject, int action, boolean trailing) {
        TextView view = inlineAction(getString(action), accent, trailing);
        // Keep the field name in TalkBack's action list, never the field value.
        view.setContentDescription(getString(subject) + " · " + view.getText());
        return view;
    }

    private TextView inlineAction(String label, int color, boolean trailing) {
        TextView t = new TextView(this);
        t.setText(label);
        t.setTextSize(14);
        t.setTextColor(color);
        t.setMinWidth(dp(48));
        t.setBackground(ripple(Color.TRANSPARENT, 14));
        t.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        t.setMinHeight(dp(48));
        t.setGravity(Gravity.CENTER);
        // Align the trailing inline link flush with the card's right edge (matching Pause / Revoke All / Switch).
        t.setPadding(dp(10), dp(8), trailing ? dp(2) : dp(10), dp(8));
        return t;
    }

    private View settingRow(String title, TextView detail, View control) {
        return settingRow(text(title, 16, ink, true), detail, control);
    }

    private View settingRow(TextView label, TextView detail, View control) {
        LinearLayout col = new LinearLayout(this);
        col.setOrientation(LinearLayout.VERTICAL);
        col.addView(label);
        col.addView(detail, topMargin(2));

        LinearLayout row = new LinearLayout(this);
        row.setGravity(Gravity.CENTER_VERTICAL);
        boolean stack = compactWidth() && control instanceof Button && !(control instanceof Switch);
        if (stack) row.setOrientation(LinearLayout.VERTICAL);
        row.addView(col, stack ? topMargin(0) : weighted());
        LinearLayout.LayoutParams clp = stack ? topMargin(8) : wrap();
        if (!stack) clp.leftMargin = dp(12);
        row.addView(control, clp);
        return row;
    }

    private void addDivider(LinearLayout card, int topDp) {
        View divider = new View(this);
        divider.setBackgroundColor(dividerColor);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(1));
        lp.topMargin = dp(topDp);
        card.addView(divider, lp);
    }

    private LinearLayout card() {
        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        int padding = dp(compactWidth() ? 16 : 20);
        card.setPadding(padding, padding, padding, padding);
        card.setBackground(rounded(surface, 24));
        return card;
    }

    private EditText field(String value, String hint, int inputType) {
        EditText e = new EditText(this);
        e.setSingleLine(true);
        e.setInputType(inputType);
        e.setText(value);
        e.setHint(hint);
        e.setHintTextColor(hintColor);
        e.setTextColor(ink);
        e.setTextSize(14);
        e.setTypeface(Typeface.MONOSPACE);
        e.setImeOptions(EditorInfo.IME_ACTION_DONE);
        e.setPadding(dp(14), dp(12), dp(14), dp(12));
        e.setMinHeight(dp(48));
        e.setMinimumHeight(dp(48));
        if (Build.VERSION.SDK_INT >= 26) e.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        GradientDrawable bg = rounded(ground, 14);
        bg.setStroke(dp(1), outline);
        e.setBackground(bg);
        e.setOnFocusChangeListener((v, focused) -> {
            bg.setStroke(dp(focused ? 2 : 1), focused ? accent : outline);
            if (focused) revealFocusedField();
        });
        return e;
    }

    private void revealFocusedField() {
        if (keyboardHeight <= 0) return;
        scroll.post(() -> {
            View focused = getCurrentFocus();
            if (!(focused instanceof EditText) || keyboardHeight <= 0) return;
            Rect r = new Rect(0, 0, focused.getWidth(), focused.getHeight());
            scroll.offsetDescendantRectToMyCoords(focused, r);
            int top = scroll.getScrollY() + scroll.getPaddingTop() + dp(36);
            int bottom = scroll.getScrollY() + scroll.getHeight() - keyboardHeight - dp(16);
            if (r.bottom > bottom) {
                scroll.smoothScrollBy(0, r.bottom - bottom);
            } else if (r.top < top) {
                scroll.smoothScrollBy(0, r.top - top);
            }
        });
    }

    private LinearLayout.LayoutParams fieldParams() {
        return topMargin(8);
    }

    private TextView text(String value, int sp, int color, boolean medium) {
        TextView t = new TextView(this);
        t.setText(value);
        t.setTextSize(sp);
        t.setTextColor(color);
        if (medium) t.setTypeface(sp >= 18 ? Typeface.DEFAULT_BOLD
                : Typeface.create("sans-serif-medium", Typeface.NORMAL));
        return t;
    }

    private Button button(String label, boolean primary) {
        Button b = new Button(this);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextSize(14);
        b.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        b.setMinWidth(dp(48));
        b.setMinimumWidth(dp(48));
        b.setMinHeight(dp(48));
        b.setMinimumHeight(dp(48));
        b.setPadding(dp(12), dp(10), dp(12), dp(10));
        b.setStateListAnimator(null);
        styleButton(b, primary);
        return b;
    }

    /** Shows a question whose yes takes something away; that button is red. */
    private AlertDialog askDanger(AlertDialog.Builder question) {
        AlertDialog dialog = question.show();
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setTextColor(danger);
        return dialog;
    }

    private Button dangerButton(String label) {
        Button b = button(label, false);
        b.setTextColor(danger);
        b.setTag(null);
        return b;
    }

    private void styleButton(Button b, boolean primary) {
        Object current = b.getTag();
        if (current != null && (Boolean) current == primary) return;
        b.setTag(primary);
        int fill = primary ? primaryFill : b == statusActionBtn ? surface : controlColor;
        b.setBackground(ripple(fill, 14));
        b.setTextColor(primary ? Color.WHITE : ink);
    }

    private GradientDrawable rounded(int fill, int radius) {
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(radius));
        bg.setColor(fill);
        return bg;
    }

    private RippleDrawable ripple(int fill, int radius) {
        int feedback = fill == primaryFill ? Color.WHITE : accent;
        return new RippleDrawable(ColorStateList.valueOf(withAlpha(feedback, 0x28)),
                rounded(fill, radius), rounded(Color.WHITE, radius));
    }

    private LinearLayout buttonRow(Button first, Button second) {
        LinearLayout row = new LinearLayout(this);
        if (compactWidth()) {
            row.setOrientation(LinearLayout.VERTICAL);
            row.addView(first);
            row.addView(second, topMargin(8));
        } else {
            row.addView(first, weighted());
            LinearLayout.LayoutParams lp = weighted();
            lp.leftMargin = dp(8);
            row.addView(second, lp);
        }
        return row;
    }

    private static void setText(TextView view, String value) {
        if (!value.contentEquals(view.getText())) view.setText(value);
    }

    private static void setEnabled(View v, boolean enabled) {
        v.setEnabled(enabled);
        v.setAlpha(enabled ? 1f : 0.4f);
    }

    private static int withAlpha(int color, int alpha) {
        return (color & 0x00FFFFFF) | (alpha << 24);
    }

    private LinearLayout.LayoutParams wrap() {
        return new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    private LinearLayout.LayoutParams topMargin(int dps) {
        return topMargin(dps, false);
    }

    private LinearLayout.LayoutParams topMargin(int dps, boolean wrapWidth) {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                wrapWidth ? ViewGroup.LayoutParams.WRAP_CONTENT : ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(dps);
        return lp;
    }

    private int dp(float v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }
}
