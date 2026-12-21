// What to tell a person who sets up the phone by hand, without USB debugging.
import {AGENTS} from './agents.js';
import {VERSION} from './core.js';

export const INSTALL_PAGE = 'https://sweetheart-dev.github.io/secondphone/get/';
/** What the QR code holds: scanning it downloads the APK at once, with no page in between. */
export const APK_URL = 'https://github.com/sweetheart-dev/secondphone/releases/latest/download/secondphone.apk';
const URL_HINT = '<MCP URL from the Home tab>';

/** The line to type on the phone when it should use your own relay. @param {string} [domain] */
export const relayStep = domain =>
  'Use your own relay: in SecondPhone open Settings, then Network, and set Relay address (host:port) to relay.'+(domain??'<your domain>')+':443. Your phone gets a new address under that domain.';

const USB = 'npx -y github:sweetheart-dev/secondphone#v'+VERSION+' setup --usb';
/** Google Play Protect blocks installing, from a browser, an app that asks for accessibility or notification access
 * (https://developers.google.com/android/play-protect/warning-dev-guidance). An install over adb is not blocked. */
export const PLAY_PROTECT_NOTE = 'On most phones with Google Play (Galaxy included), Google Play Protect blocks this install: it stops an app downloaded in a browser that asks for accessibility. If it does, use the USB cable instead: '+USB;

/** @param {{agents?:string[],relay?:string,domain?:string,name?:string}} o */
export function phoneOnlySteps(o){
  const steps=[
    'Connect the phone to Wi-Fi and plug it into a charger.',
    'Galaxy phones: if Settings, Security and privacy, Auto Blocker is on, turn it off. It blocks installing apps from a browser.',
    'Scan the QR code with the phone camera and open the link: the APK downloads at once from github.com/sweetheart-dev/secondphone (or open '+INSTALL_PAGE+' on the phone).',
    'Open the downloaded file and tap Install. If Android asks, allow your browser to install apps (Allow from this source), then go back and tap Install.',
    'If Google Play Protect says App blocked to protect your device, with only OK, the phone cannot get past it: tap OK, plug the phone into a computer, switch on USB debugging, and run: '+USB+' (an install over USB is not blocked).',
    'Open SecondPhone. Its Finish setup screen leads the rest: tap Accessibility service once; Android 13 and newer then say the setting is restricted.',
    'Tap Open App Info, then the three dots at the top right, then Allow restricted settings.',
    'Back in SecondPhone, switch on Notifications, Accessibility service, Notification access and Battery optimization, one after another.',
  ];
  if(o.relay==='self')steps.push(relayStep(o.domain));
  steps.push('Wait until the Home tab shows Live · Relay. The first time this takes a few minutes. The MCP URL is shown under it.',
    'Connect your AI (below). On the phone, tap Connect a new AI on the Home tab; on the consent page type the code, or press Approve on the phone instead and tap the number the page shows.',
    'Stuck? Plug the phone into a computer, switch on USB debugging, and run: '+USB);
  const agents=(o.agents??['muse']).map(name=>{
    const a=AGENTS[name];
    if(a.kind==='cli')return {agent:name,label:a.label,steps:['When the Home tab shows the MCP URL, give it to your AI (type it, or send a screenshot of the Home tab), or run on your computer: secondphone connect --agent '+name+(o.name?' --name '+o.name:'')+' --url '+URL_HINT,...a.signIn(URL_HINT)]};
    return {agent:name,label:a.label,steps:a.signIn(URL_HINT)};
  });
  return {warning:PLAY_PROTECT_NOTE,installPage:INSTALL_PAGE,apkUrl:APK_URL,steps,agents};
}
