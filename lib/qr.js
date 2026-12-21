// A QR code a person can scan from a screen, even when an AI ran the command: big text for the terminal, and a page
// opened in the browser, since an AI's tool output is often folded away from the person.
import {createRequire} from 'node:module';
import {spawn} from 'node:child_process';
import {mkdirSync, writeFileSync} from 'node:fs';
import {homedir} from 'node:os';
import {join} from 'node:path';

const require = createRequire(import.meta.url);
const QRCode = require('qrcode-terminal/vendor/QRCode');
const LEVEL = require('qrcode-terminal/vendor/QRCode/QRErrorCorrectLevel');

/** @param {string} text @returns {boolean[][]} dark modules, row by row */
export function qrMatrix(text){
  const q=new QRCode(-1,LEVEL.M);
  q.addData(text);
  q.make();
  const n=q.getModuleCount();
  return Array.from({length:n},(_,r)=>Array.from({length:n},(_,c)=>Boolean(q.isDark(r,c))));
}

/** Two characters per module, light modules drawn as blocks so it reads on a dark terminal. Plain text: no colour codes. @param {string} text */
export function bigQr(text){
  const m=qrMatrix(text), quiet=2, n=m.length+quiet*2;
  const rows=[];
  for(let r=0;r<n;r++){
    let line='';
    for(let c=0;c<n;c++){
      const inside=r>=quiet&&c>=quiet&&r<n-quiet&&c<n-quiet;
      line+=inside&&m[r-quiet][c-quiet]?'  ':'██';
    }
    rows.push(line);
  }
  return rows.join('\n');
}

/** @param {string} text */
export function qrSvg(text){
  const m=qrMatrix(text), quiet=4, n=m.length+quiet*2;
  let path='';
  m.forEach((row,r)=>row.forEach((dark,c)=>{if(dark)path+='M'+(c+quiet)+' '+(r+quiet)+'h1v1h-1z';}));
  return '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 '+n+' '+n+'" shape-rendering="crispEdges" role="img" aria-label="QR code">'+
    '<rect width="'+n+'" height="'+n+'" fill="#fff"/><path d="'+path+'" fill="#000"/></svg>';
}

const escHtml=s=>s.replace(/[&<>"]/g,ch=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[ch]));

/** @param {string} url @param {string} title @param {string[]} lines */
export function qrPage(url,title,lines){
  return '<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">'+
    '<title>'+escHtml(title)+'</title><style>body{font:18px/1.5 system-ui,sans-serif;margin:0;padding:32px;background:#f3f6fa;color:#162235;text-align:center}'+
    'svg{width:min(80vmin,520px);height:auto;background:#fff;border-radius:16px;padding:8px}details{display:inline-block;text-align:left;max-width:640px;color:#506076}summary{cursor:pointer}code{font-size:14px;word-break:break-all}</style></head><body>'+
    '<h1>'+escHtml(title)+'</h1>'+qrSvg(url)+'<p>Then open SecondPhone on the phone: it shows each next step.</p>'+
    '<details><summary>Steps</summary><ol>'+lines.map(l=>'<li>'+escHtml(l)+'</li>').join('')+'</ol><p><code>'+escHtml(url)+'</code></p></details></body></html>';
}

/**
 * Write the page to ~/.secondphone and open it in the default browser. Returns the file path; opening is best effort.
 * @param {string} url @param {string} title @param {string[]} lines @param {{open?:boolean}} [o]
 */
export function showQrPage(url,title,lines,o={}){
  const dir=join(homedir(),'.secondphone');
  mkdirSync(dir,{recursive:true});
  const file=join(dir,'install-qr.html');
  writeFileSync(file,qrPage(url,title,lines),{mode:0o644});
  // Only for a person at a terminal: never from tests, CI or a pipe.
  if(o.open!==false&&process.stdout.isTTY&&!process.env.CI&&!process.env.SECONDPHONE_NO_BROWSER){
    const [cmd,args]=process.platform==='darwin'?['open',[file]]:process.platform==='win32'?['cmd',['/c','start','',file]]:['xdg-open',[file]];
    try{
      const child=spawn(cmd,args,{stdio:'ignore',detached:true});
      child.on('error',()=>{});
      child.unref();
    }catch{/* no browser here; the terminal QR and the file path remain */}
  }
  return file;
}
