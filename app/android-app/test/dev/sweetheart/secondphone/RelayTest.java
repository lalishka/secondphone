package dev.sweetheart.secondphone;

final class RelayTest {
    static void run() {
        Check.eq("relay.sp.log8.kr:443", RelayAddress.normalize("relay.sp.log8.kr"), "default relay port");
        Check.eq("relay.example.com:8443", RelayAddress.normalize("Relay.Example.com:8443"), "custom relay address");
        Check.eq("", RelayAddress.normalize("https://relay.example.com"), "URL is not an address");
        Check.eq("", RelayAddress.normalize("user@relay.example.com:443"), "user info refused");
        Check.eq("", RelayAddress.normalize("relay.example.com:65536"), "invalid port refused");

        BridgeState.update(bs -> {
            bs.funnelReady = true;
            bs.tsOnline = true;
            TsEvents.apply(bs, "RELAY_OFFLINE", false, true, 100L, UiStrings.english());
        });
        Check.that(!BridgeState.get().funnelReady && !BridgeState.get().tsOnline, "offline clears ready");
        BridgeState.update(bs -> {
            TsEvents.apply(bs, "RELAY_ONLINE", false, true, 200L, UiStrings.english());
        });
        Check.that(BridgeState.get().tsOnline && !BridgeState.get().funnelReady, "tunnel online before certificate ready");
        BridgeState.update(bs -> {
            TsEvents.apply(bs, "MCP_URL=https://device.sp.log8.kr/mcp", false, true, 200L, UiStrings.english());
            TsEvents.apply(bs, "RELAY_READY", false, true, 200L, UiStrings.english());
        });
        Check.that(BridgeState.get().funnelReady, "relay ready after certificate");

        MainUi.Inputs in = new MainUi.Inputs();
        in.st = BridgeState.get();
        in.relayMode = true;
        in.pairingCode = "123456";
        in.appVersion = "0.2.0";
        MainUi ui = MainUi.of(in);
        Check.eq("Relay connection", ui.tsTitle, "relay setup step");
        Check.eq("Connected", ui.statusTitle, "live banner confirms connection");
        Check.that(ui.statusDetail.startsWith("Relay · "), "live banner identifies relay");
        Check.that(ui.setupPrompt != null && ui.setupPrompt.contains("https://device.sp.log8.kr/mcp"), "pairing prompt includes relay MCP URL");
    }
}
