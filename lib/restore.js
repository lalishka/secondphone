import {PKG} from './core.js';

const PERMISSION='android.permission.WRITE_SECURE_SETTINGS';

/** What the permission is and what SecondPhone does with it, in setup, doctor and update. @param {string} [locale] */
export function restoreLine(locale=Intl.DateTimeFormat().resolvedOptions().locale){
  return /^ko\b/i.test(locale)?'접근성이 저절로 꺼지면 AI 가 다시 켤 수 있음 (보안 설정 쓰기 권한, SecondPhone 자기 접근성에만 씀 · 주인이 끄면 그대로 둠) · 거두기: adb shell pm revoke '+PKG+' '+PERMISSION
    :'If Android turns SecondPhone\'s accessibility off, an AI can turn it on again (permission to write secure settings, used for SecondPhone\'s own accessibility only; it stays off if you turn it off) · take it back: adb shell pm revoke '+PKG+' '+PERMISSION;
}

/**
 * Lets SecondPhone turn its own accessibility service on again without a cable. Android gives this
 * permission only over adb, and only to an app that asks for it (0.4.12 and newer).
 * undefined: the app on the phone does not ask for it. false: the phone refused.
 * @param {{shell:Function,user:string}} d @returns {'granted'|'already'|false|undefined}
 */
export function allowRestore(d){
  const dump=()=>d.shell(['dumpsys','package',PKG],{optional:true})??'';
  const before=dump();
  if(!before.includes(PERMISSION))return undefined;
  if(before.includes(PERMISSION+': granted=true'))return 'already';
  d.shell(['pm','grant','--user',d.user,PKG,PERMISSION],{optional:true});
  return dump().includes(PERMISSION+': granted=true')?'granted':false;
}

/** Some makers keep it from adb until a second switch in Developer options is on. */
export const RESTORE_REFUSED='The phone did not let SecondPhone turn its accessibility service on by itself. On Xiaomi phones, also turn on USB debugging (Security settings) in Developer options, then run secondphone doctor. Everything else works without it.';
