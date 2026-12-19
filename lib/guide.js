// What to tell a person who sets up the phone by hand, without USB debugging.
import {AGENTS} from './agents.js';

export const INSTALL_PAGE = 'https://sweetheart-dev.github.io/secondphone/get/';
const URL_HINT = '<MCP URL from the Home tab>';

/** The line to type on the phone when it should use your own relay. @param {string} [domain] */
export const relayStep = domain =>
  'Use your own relay: in SecondPhone open Settings, then Network, and set Relay address (host:port) to relay.'+(domain??'<your domain>')+':443. Your phone gets a new address under that domain.';

/** @param {{agents?:string[],relay?:string,domain?:string}} o */
export function phoneOnlySteps(o){
  const steps=[
    'Connect the phone to Wi-Fi and plug it into a charger.',
    'Galaxy phones: if Settings, Security and privacy, Auto Blocker is on, turn it off. It blocks installing apps from a browser.',
    'Open '+INSTALL_PAGE+' on the phone (or scan the QR code with the phone camera). Download the APK and install it; allow the browser to install apps when Android asks. The download must come from github.com/sweetheart-dev/secondphone.',
    'Open SecondPhone. Under Finish setup, tap Accessibility service once. Android 13 and newer then show a notice that the setting is restricted.',
    'Tap Open App Info, then the three dots at the top right, then Allow restricted settings.',
    'Back in SecondPhone, switch on Notifications, Accessibility service, Notification access and Battery optimization, one after another.',
  ];
  if(o.relay==='self')steps.push(relayStep(o.domain));
  steps.push('Wait until the Home tab shows Live · Relay. The first time this takes a few minutes. The MCP URL is shown under it.',
    'Connect your AI (below). When it asks for a code, tap Connect a new AI on the Home tab.',
    'Stuck? Plug the phone into a computer, switch on USB debugging, and run: npx github:sweetheart-dev/secondphone setup --usb');
  const agents=(o.agents??['muse']).map(name=>{
    const a=AGENTS[name];
    if(a.kind==='cli')return {agent:name,label:a.label,steps:['When the Home tab shows the MCP URL, run on your computer: secondphone connect --agent '+name+' --url '+URL_HINT,...a.signIn(URL_HINT)]};
    return {agent:name,label:a.label,steps:a.signIn(URL_HINT)};
  });
  return {installPage:INSTALL_PAGE,steps,agents};
}
