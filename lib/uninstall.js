// Remove SecondPhone: AI registrations, the phone app, and a self-hosted relay.
import {removalPlan, removeRegistration, APP_REMOVAL} from './agents.js';

/** @typedef {{target:string,say:string,run?:()=>void}} Step */

/** @returns {Step[]} */
export function agentSteps(){
  return removalPlan().map(row=>({target:'agents',say:'Remove the '+row.label+' entry: '+row.program+' '+row.args.join(' '),run:()=>removeRegistration(row)}));
}

/** What only a person can do, by target. @param {{agents:boolean,phone:boolean,phoneReachable:boolean,relay:boolean}} t */
export function manualSteps(t){
  const out=[];
  if(t.agents)out.push(...APP_REMOVAL);
  if(t.phone&&!t.phoneReachable)out.push('No phone over adb. On the phone: Settings, Apps, SecondPhone, Uninstall. Android removes its accessibility, notification and battery permissions with it.',
    'Or plug it in with USB debugging on and run: secondphone uninstall --phone');
  if(t.phone)out.push('Removing the app deletes the phone\'s key: a reinstall gets a new address, and every AI must pair again.');
  return out;
}
