import {PKG} from './core.js';

/** @typedef {{shell:Function,user:string}} Phone */

/** @param {Phone} d @param {string} op */
const readOp=(d,op)=>d.shell(['appops','get','--user',d.user,PKG,op],{optional:true})??'';
/** @param {Phone} d @param {string} op @param {string} mode */
const setOp=(d,op,mode)=>d.shell(['appops','set','--user',d.user,PKG,op,mode],{optional:true});

/** What can stop an app in the background besides battery optimization. Reads only. @param {Phone} d @param {number} sdk */
export function readBackground(d,sdk){
  // The battery page's Restricted. No entry means allowed.
  const limited=sdk>=28&&/RUN_ANY_IN_BACKGROUND:\s*(ignore|deny)\b/.test(readOp(d,'RUN_ANY_IN_BACKGROUND'));
  // Android 12 and newer force stop an app nobody opened for months ("Pause app activity if unused"). ignore: switched off for this app.
  // Not for an app whose accessibility service or notification access is on: its switch is off and greyed out in Settings, whatever
  // this says. So no warning; setup and update still switch it off, for a time when neither is on.
  const unused=sdk<31?'':readOp(d,'AUTO_REVOKE_PERMISSIONS_IF_UNUSED');
  const pausable=/No operations|:\s*(allow|default)\b/.test(unused);
  return {limited,pausable};
}

/** Fixes both over adb; what the phone does not take is left as it is. Returns what changed. @param {Phone} d @param {number} sdk */
export function allowBackground(d,sdk){
  const before=readBackground(d,sdk);
  if(before.limited)setOp(d,'RUN_ANY_IN_BACKGROUND','allow');
  if(before.pausable)setOp(d,'AUTO_REVOKE_PERMISSIONS_IF_UNUSED','ignore');
  const after=before.limited||before.pausable?readBackground(d,sdk):before;
  return [
    ...(before.limited&&!after.limited?['Background use allowed (the battery setting was Restricted)']:[]),
    ...(before.pausable&&!after.pausable?['Pause app activity if unused: off for SecondPhone']:[])
  ];
}

/** Whether a PIN, pattern or password locks the phone; undefined when the phone does not say. @param {Phone} d */
export function hasCredential(d){
  const m=(d.shell(['dumpsys','window','policy'],{optional:true})??'').match(/^\s*secure=(true|false)\s*$/m);
  return m?m[1]==='true':undefined;
}

export const LOCK_ON='PIN, pattern or password: after a restart SecondPhone comes back only once you unlock the phone';
export const LOCK_OFF='None or Swipe: SecondPhone comes back by itself after a restart; whoever holds the phone can open it';
export const GALAXY='Only you can set these, on the phone: Settings → Battery → Background usage limits → Never sleeping apps → add SecondPhone; Settings → Device care → Auto optimization → Auto restart → off';

/** @param {Phone} d */
export const isGalaxy=d=>/^samsung$/i.test((d.shell(['getprop','ro.product.manufacturer'],{optional:true})??'').trim());
