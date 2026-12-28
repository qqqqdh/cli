// 사용법: npm --prefix ui-check run check [-- --save]   (먼저 go build -o ui-check/preview.exe ./cmd/ollacode-ui-preview)
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {open,exe} from './terminal.mjs';
import {functional,streams} from './scenario.mjs';
const sizes=[[60,22],[100,30],[156,35]],dir=fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(),'ui-check-')));
fs.writeFileSync(path.join(dir,'control.txt'),'\x1b[31m빨강\x07');
fs.writeFileSync(path.join(dir,'sample.txt'),'한글 본문\r\n둘째 줄');
const q=(a,p)=>{a=a.filter(x=>x!=null).sort((x,y)=>x-y);return +a[Math.max(0,Math.ceil(a.length*p)-1)].toFixed(2);};
try{
  // Each replay owns its PTY until the trace has flushed.
  const f=[];for(const [w,h] of sizes)f.push(await functional(w,h,dir));
  const s=[];for(const [w,h] of sizes)s.push(...await streams(w,h,dir));
  const shells={};
  if(process.platform==='win32')for(const shell of ['cmd','powershell']){
    const r=open({cols:100,rows:30,cwd:dir,shell});const c=[];
    try{
      if(!await r.wait(x=>x.includes('대기 0'),45000))throw Error(shell+' 시작 실패');
      r.p.write('한글');c.push(await r.wait(x=>x.includes('❯ 한글▏'),6000));
      r.p.write('\x15/read sample.txt');if(!await r.wait(x=>x.includes('sample.txt▏'),6000))throw Error(shell+' /read 입력 미반영');r.p.write('\r');c.push(await r.wait(x=>/한글 본문/.test(x),30000));
      r.p.write('\x1b[<64;4;6M');r.p.write('\x04');
      // The shell output from before the program must be back, followed by its next line.
      c.push(await r.wait(x=>x.includes('BEFORE')&&x.includes('AFTER')&&!x.includes('UI LAB'),15000));
    }finally{c.push(await r.quit()&&r.code===0);}
    shells[shell]=c.every(Boolean)||c;
  }
  for(const r of f)r.scenes.completed=s.find(x=>x.cols===r.cols&&x.completed).completed;
  const base=JSON.parse(fs.readFileSync(new URL('./lab-scenes.json',import.meta.url),'utf8'));
  let same=0;const differ=[];
  for(const r of f)for(const [name,want] of Object.entries(base[r.cols]))if((r.scenes[name]??'').split('\n').map(l=>l.trimEnd()).join('\n')===want)same++;else differ.push(r.cols+' '+name);
  const count=(k)=>f.reduce((n,r)=>n+Object.values(r.checks).filter((v,i)=>k(i,r)&&v).length,0),total=k=>f.reduce((n,r)=>n+Object.values(r.checks).filter((_,i)=>k(i,r)).length,0);
  const lab=(i,r)=>i<r.old,fresh=(i,r)=>i>=r.old,streamOk=s.filter(x=>x.done&&x.seen>35).length,started=s.filter(x=>x.started).length;
  const result={date:new Date().toISOString(),platform:process.platform,node:process.version,exe:path.basename(exe),
    labChecks:`${count(lab)+started+streamOk+(f.filter(r=>r.checks.exit).length)}/${total(lab)+s.length*2+3}`,newChecks:`${count(fresh)}/${total(fresh)}`,
    scenes:{same,differ},
    stream:{runs:s.length,emitted:s.reduce((n,x)=>n+x.emit,0),applied:s.reduce((n,x)=>n+x.apply,0),drawn:s.reduce((n,x)=>n+x.view,0),
      seen:s.reduce((n,x)=>n+Math.min(50,x.seen),0),expectedSeen:s.length*50,finished:s.filter(x=>x.done).length,
      gapP95:q(s.flatMap(x=>x.gaps),.95),gapMax:q(s.flatMap(x=>x.gaps),1),deliveryMaxMs:q(s.map(x=>x.lagMs),1),
      keyP50:q(s.flatMap(x=>x.keys),.5),keyP95:q(s.flatMap(x=>x.keys),.95),idleKeyP50:q(s.flatMap(x=>x.idle),.5),idleKeyP95:q(s.flatMap(x=>x.idle),.95),keysLost:s.flatMap(x=>[...x.keys,...x.idle]).filter(x=>x==null).length,
      lostHeader:s.reduce((n,x)=>n+x.lostHeader,0),clears:s.reduce((n,x)=>n+x.clears,0)},shells};
  console.log(JSON.stringify(result,null,1));
  for(const r of f)for(const x of r.failed)console.log('FAIL '+x);
  for(const x of s)if(!x.done||x.badFrames.length)console.log('STREAM',x.cols,JSON.stringify(x.badFrames),x.last);
  for(const d of differ){const [c,n]=d.split(' '),a=base[c][n].split('\n'),b=(f.find(r=>r.cols==c).scenes[n]??'').split('\n');
    a.forEach((l,i)=>{if(l!==b[i])console.log('DIFF',d,i,'\n  lab '+l+'\n  now '+b[i]);});}
  if(process.argv.includes('--save'))fs.writeFileSync(new URL('./results-'+process.platform+'.json',import.meta.url),JSON.stringify(result,null,1)+'\n');
  const st=result.stream;
  if(differ.length||started!==s.length||f.some(r=>r.failed.length)||streamOk!==s.length||st.emitted!==st.applied||st.lostHeader||st.keysLost||Object.values(shells).some(x=>x!==true))process.exitCode=1;
}catch(e){console.error(e);process.exitCode=1;}finally{await fs.promises.rm(dir,{recursive:true,force:true,maxRetries:12,retryDelay:200});process.exit();}
