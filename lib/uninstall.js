// Remove SecondPhone: AI registrations, the Mac agent, the phone app, and a self-hosted relay.
import {spawnSync} from 'node:child_process';
import {existsSync, renameSync} from 'node:fs';
import {homedir} from 'node:os';
import {join} from 'node:path';
import {removalPlan, removeRegistration, APP_REMOVAL} from './agents.js';

export const MAC_LABEL = 'dev.sweetheart.secondphone-mac';
export const macPlist = () => join(homedir(),'Library','LaunchAgents',MAC_LABEL+'.plist');

/** @typedef {{target:string,say:string,run?:()=>void}} Step */

/** Mac agent LaunchAgent: stop it and move its plist aside. Its key stays, so a reinstall keeps the address. @returns {Step[]} */
export function macSteps(){
  if(process.platform!=='darwin'||!existsSync(macPlist()))return [];
  const uid=String(process.getuid?.()??'');
  const stamp=new Date().toISOString().slice(0,10);
  return [
    {target:'mac',say:'Stop the Mac agent: launchctl bootout gui/'+uid+'/'+MAC_LABEL,
      run:()=>{spawnSync('launchctl',['bootout','gui/'+uid+'/'+MAC_LABEL],{timeout:20000});}},
    {target:'mac',say:'Move ~/Library/LaunchAgents/'+MAC_LABEL+'.plist aside to '+MAC_LABEL+'.plist.removed-'+stamp+' so it does not start at login',
      run:()=>renameSync(macPlist(),macPlist()+'.removed-'+stamp)},
  ];
}

/** @returns {Step[]} */
export function agentSteps(){
  return removalPlan().map(row=>({target:'agents',say:'Remove the '+row.label+' entry: '+row.program+' '+row.args.join(' '),run:()=>removeRegistration(row)}));
}

/** What only a person can do, by target. @param {{agents:boolean,phone:boolean,phoneReachable:boolean,relay:boolean}} t */
export function manualSteps(t){
  const out=[];
  if(t.agents)out.push(...APP_REMOVAL,'The Mac agent keeps its key in ~/Library/Application Support/SecondPhoneMac. Delete that folder yourself only if you never want the same Mac address back.');
  if(t.phone&&!t.phoneReachable)out.push('No phone over adb. On the phone: Settings, Apps, SecondPhone, Uninstall. Android removes its accessibility, notification and battery permissions with it.',
    'Or plug it in with USB debugging on and run: secondphone uninstall --phone');
  if(t.phone)out.push('Removing the app deletes the phone\'s key: a reinstall gets a new address, and every AI must pair again.');
  return out;
}
