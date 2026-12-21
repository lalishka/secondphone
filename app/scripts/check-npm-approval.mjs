#!/usr/bin/env node
// Run by npm-publish.yml before it publishes: the CLI goes to npm only with key 2's
// approval of the same release, checked against the keys this tree pins.
//   node app/scripts/check-npm-approval.mjs v0.4.0
import {readFileSync} from 'node:fs';
import {APPROVAL_FILE, readApproval} from '../../lib/approval.js';

const tag=process.argv[2]??'';
const die=m=>{console.error(m);process.exit(1);};
if(!/^v\d+\.\d+\.\d+$/.test(tag))die(tag+' is not a release tag.');
const version=JSON.parse(readFileSync(new URL('../../package.json',import.meta.url),'utf8')).version;
if('v'+version!==tag)die('package.json is '+version+', the tag is '+tag+'.');
const url='https://github.com/sweetheart-dev/secondphone/releases/download/'+tag+'/'+APPROVAL_FILE;
const r=await fetch(url,{signal:AbortSignal.timeout(30000)});
if(!r.ok)die('No owner approval on '+tag+' yet (HTTP '+r.status+'). Run release-approve first.');
const p=readApproval(await r.text());
if(p.version!==version||p.npm!==version)die('The approval is for '+p.version+' (npm '+p.npm+'), not '+version+'.');
if(p.halt)die(tag+' is halted.');
if(Date.now()/1000>=p.expires)die('The approval of '+tag+' has expired.');
console.log('Owner approval of '+tag+' verified (serial '+p.serial+').');
