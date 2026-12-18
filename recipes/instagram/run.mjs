// Use an already paired Mac MCP client. Its call function returns decoded tool JSON.
import {readFileSync,statSync} from 'node:fs';
import {resolve} from 'node:path';
import {spawnSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';

/** @param {string} dir Local originals in filename order.
 * @param {()=>Promise<Buffer>} capture Original-size, unscaled screenshot. */
export function photoMatcher(dir,capture) {
  return async bounds=>{
    const image=await capture();
    if(!Buffer.isBuffer(image))return null;
    const proc=spawnSync(process.env.PYTHON||'python3',[
      fileURLToPath(new URL('match.py',import.meta.url)),dir,JSON.stringify(bounds)
    ],{input:image,timeout:8000,env:{...process.env,SECONDPHONE_TOKEN:undefined,SECONDPHONE_MCP_URL:undefined}});
    return proc.status===0?JSON.parse(proc.stdout.toString()):null;
  };
}

/** @param {(name:string, params:object)=>Promise<any>} call
 * @param {Record<string,unknown>} args
 * @param {(bounds:number[][])=>Promise<number[]|null>} match */
export async function runCarousel(call,args,match) {
  const started=Date.now(), timings=[], logs=[];
  const finish=r=>({...r,elapsed_ms:Date.now()-started,timings_ms:timings,logs});
  const stopped=status=>finish({status,sent:false});
  const fields=['album','count','caption','audio','schedule_at','expect_account','dry_run'];
  if(!args || Object.keys(args).some(k=>!fields.includes(k)) || typeof match!=='function')return stopped('invalid_args');
  const input={dry_run:true,...args};
  let phase={}, sent=false;
  for(let i=0;i<5;i++) {
    const begin=Date.now();
    let out;
    try {
      out=await call('phone_run_script',{name:'ig_schedule_carousel',args:{...input,...phase},timeout_ms:60000});
    } catch {
      return sent?finish({status:'unconfirmed',sent:true,confirmed:false}):finish({status:'unknown',sent:null});
    }
    timings.push(Date.now()-begin);
    logs.push(...(out.logs||[]));
    if(out.outcome==='unknown' || !out.ok || !out.result){
      if(sent)return finish({status:'unconfirmed',sent:true,confirmed:false});
      if(out.outcome==='not_sent')return stopped(out.error_code||'not_sent');
      return finish({status:'unknown',sent:null});
    }
    const r=out.result;
    if(r.status==='match_photos' && i===0){
      let order;
      try{order=await match(r.bounds);}catch{return stopped('photo_mismatch');}
      if(!Array.isArray(order))return stopped('photo_mismatch');
      phase={_step:'compose',_order:order,_bounds:r.bounds,_at:r.at};
    }else if(r.status==='continue_time' && !sent && i>0){
      phase={_step:'time',_at:r.at};
    }else if(r.status==='check_list' && r.sent && !sent && input.dry_run===false){
      sent=true;
      phase={_step:'check',_at:r.at};
    }else{
      if(sent && !r.confirmed)return finish({status:'unconfirmed',sent:true,confirmed:false});
      return finish(r);
    }
  }
  return sent?finish({status:'unconfirmed',sent:true,confirmed:false}):stopped('input_limit');
}


/** @param {string} url @param {string} token @param {typeof fetch} send */
export function connect(url,token,send=fetch) {
  if(!/^https:\/\/[a-z0-9-]+\.sp\.log8\.kr\/mcp$/.test(url)||!token)throw Error('Invalid MCP endpoint or authorization');
  let id=0;
  return async (name,params)=>{
    if(!['phone_run_script','phone_screenshot','phone_release','phone_status','phone_scripts'].includes(name)
        || (name==='phone_scripts' && params.action!=='get')
        || (name==='phone_run_script' && params.name!=='ig_schedule_carousel'))throw Error('Unsupported tool');
    const res=await send(url,{method:'POST',redirect:'error',signal:AbortSignal.timeout(70000),
      headers:{'content-type':'application/json',authorization:'Bearer '+token},
      body:JSON.stringify({jsonrpc:'2.0',id:++id,method:'tools/call',params:{name,arguments:params}})});
    if(!res.ok)throw Error('MCP request failed');
    const {result}=await res.json();
    const data=JSON.parse(result.content.find(c=>c.type==='text').text);
    if(name!=='phone_screenshot')return data;
    if(data.package!=='com.instagram.android' || data.image_width!==1080 || data.screen_width!==1080 ||
        data.image_height!==2340 || data.screen_height!==2340)throw Error('Unexpected gallery capture');
    return Buffer.from(result.content.find(c=>c.type==='image').data,'base64');
  };
}

async function cli(){
  const folder=process.argv[2];
  if(process.argv.length!==3 || !statSync(folder,{throwIfNoEntry:false})?.isDirectory())throw Error('folder');
  const input=JSON.parse(readFileSync(0,'utf8'));
  const call=connect(process.env.SECONDPHONE_MCP_URL,process.env.SECONDPHONE_TOKEN);
  const status=await call('phone_status',{});
  if(status.paused || status.is_locked || status.foreground_package!=='com.instagram.android')throw Error('phone');
  const saved=await call('phone_scripts',{action:'get',name:'ig_schedule_carousel'});
  if(saved.script?.code!==readFileSync(new URL('recipe.js',import.meta.url),'utf8'))throw Error('version');
  const match=photoMatcher(folder,()=>call('phone_screenshot',{max_width:1080,quality:95}));
  try{
    const result=await runCarousel(call,input,match);
    console.log(JSON.stringify(result));
    if(!['dry_run','scheduled'].includes(result.status))process.exitCode=1;
  }finally{
    await call('phone_release',{}).catch(()=>console.error('Check the screen lease.'));
  }
}
if(process.argv[1] && resolve(process.argv[1])===fileURLToPath(import.meta.url)){
  cli().catch(()=>{
    console.error('Check the originals folder, JSON on stdin, MCP credentials, Instagram profile and saved recipe version.');
    process.exitCode=2;
  });
}
