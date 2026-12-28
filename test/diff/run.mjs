// 2.0.22 기준 커밋과 현재 소스를 같은 입력으로 실행해 결과, 승인, 화면, 파일 바이트를 비교합니다.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {execFileSync,spawn} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {chat} from './chat.mjs';
import {desktop} from './desktop.mjs';
import {scenarios} from './scenarios.mjs';
export const BASELINE='bb10f2f';
const root=fileURLToPath(new URL('../..',import.meta.url));
// 네이티브 realpath로 8.3 짧은 이름을 풉니다. 그런 폴더에서는 오류 문구의 경로 표기만 JS와 Go가 다릅니다.
const tmp=fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-diff-')));
let boxes=100;const label=()=>boxes++; // 잘린 경로가 어긋나지 않도록 길이를 맞춥니다.
const git=(...a)=>execFileSync('git',a,{cwd:root,maxBuffer:1<<28});
try{
  const base=path.join(tmp,'baseline');fs.mkdirSync(base);
  const tar=path.join(tmp,'b.tar');fs.writeFileSync(tar,git('archive',BASELINE,'bin','src','skills','package.json'));
  execFileSync(process.platform==='win32'?path.join(process.env.SystemRoot,'System32','tar.exe'):'tar',['-xf',tar,'-C',base]);
  fs.symlinkSync(path.join(root,'node_modules'),path.join(base,'node_modules'),'junction');
  const trees={js:base,go:root};
  const box=(kind,name)=>{const d=path.join(tmp,name,kind),home=path.join(d,'home'),cwd=path.join(d,'project');fs.mkdirSync(home,{recursive:true});fs.mkdirSync(cwd);
    const env={HOME:home,USERPROFILE:home,NO_COLOR:'1'};for(const k of ['PATH','PATHEXT','SystemRoot','ComSpec','TEMP','TMP','LANG'])if(process.env[k])env[k]=process.env[k];return {home,cwd,env};};
  const run=(kind,args,b,input='',worker=false)=>new Promise((ok,no)=>{
    const c=spawn(process.execPath,args,{cwd:b.cwd,env:b.env,windowsHide:true});let out='',err='';
    // Allow a single tool's 120s shell deadline to expire before killing the worker.
    const timeout=worker?150000:90000,t=setTimeout(()=>c.kill(),timeout);
    // Tool workers report each case. Bound stalls independently of the number of cases.
    c.stdout.on('data',x=>{out+=x;if(worker)t.refresh();});c.stderr.on('data',x=>err+=x);c.on('error',no);
    c.on('close',(code,signal)=>{clearTimeout(t);if(signal)err+=' '+signal+(c.killed?' timeout '+timeout+'ms':'');ok({code,out,err});});c.stdin.on('error',()=>{});c.stdin.end(input);});
  const here=path.join(root,'test','diff');
  // 시나리오를 조각으로 나눠 동시에 실행하고 원래 순서로 합칩니다.
  // Both trees launch a PowerShell per shard. Avoid paging out the baseline on busy Windows hosts.
  const lowMemory=process.platform==='win32'&&os.freemem()<2*1024**3;
  const shards=lowMemory?1:Math.max(1,Math.min(4,os.availableParallelism()>>1));
  console.log('차등 검사 · 트리당 조각 '+shards);
  // Run the timed shell alone so concurrent PowerShell startups cannot consume its deadline.
  const timed=scenarios.findIndex(s=>s.name==='shell · 시간 초과');
  assert.ok(timed>=0);
  assert.equal(scenarios[timed+1].name,'shell · 시간 초과 전 출력');
  const part=async(kind,i)=>{const b=box(kind,'tools-'+i);const r=await run(kind,[path.join(here,'worker.mjs'),trees[kind],path.join(here,'scenarios.mjs'),String(i),String(shards),String(timed)],b,'',true);
    assert.equal(r.code,0,kind+' 조각 '+i+' '+r.err.slice(-1500)+r.out.slice(-500));return JSON.parse(fs.readFileSync(path.join(b.cwd,'result.json'),'utf8'));};
  const timedJs=await part('js','timed'),timedGo=await part('go','timed');
  const tool=async kind=>{const parts=await Promise.all(Array.from({length:shards},(_,i)=>part(kind,i)));
    const results=Array.from({length:scenarios.length-2},(_,i)=>parts[i%shards][Math.floor(i/shards)]);
    const probes=kind==='js'?timedJs:timedGo;
    assert.match(probes[0].results[0].text,/\[timeout\]$/);
    assert.equal(probes[1].results[0].text,'a\n[timeout]');
    results.splice(timed,0,...probes);
    assert.deepEqual(results.map(s=>s.name),scenarios.map(s=>s.name));
    return results;};
  const exe=process.platform==='win32'?'.exe':'',fake=path.join(tmp,'fakebin');fs.mkdirSync(fake);
  execFileSync('go',['build','-o',path.join(fake,'codex'+exe),'./test/diff/fakecli'],{cwd:root,stdio:'inherit'});
  for(const n of ['claude','agy'])fs.copyFileSync(path.join(fake,'codex'+exe),path.join(fake,n+exe));
  const help=[...fs.readFileSync(path.join(base,'src','runtime.js'),'utf8').matchAll(/--[a-z][a-z-]+/g)].map(m=>m[0]).join(' ');
  const cli=async kind=>{const b=box(kind,'cli');Object.assign(b.env,{PATH:fake+path.delimiter+b.env.PATH,FAKE_HELP:help});
    const r=await run(kind,[path.join(here,'cli-worker.mjs'),trees[kind],path.join(here,'cli-fixtures.json')],b);
    assert.equal(r.code,0,kind+' cli '+r.err.slice(-1500));return JSON.parse(fs.readFileSync(path.join(b.cwd,'result.json'),'utf8'));};
  const bridge=process.env.OLLACODE_DESKTOP??path.join(root,'..','ollacode.mjs'),hasBridge=fs.existsSync(bridge);
  const app=k=>hasBridge?desktop(bridge,trees[k],()=>box(k,'app-'+label())):[];
  const [cliJs,cliGo,appJs,appGo,js,go,...talk]=await Promise.all([cli('js'),cli('go'),app('js'),app('go'),tool('js'),tool('go'),...['js','go'].map(k=>chat(b=>run(k,[k==='js'?path.join(base,'bin','ollacode.js'):path.join(root,'test','legacy.mjs'),...b.args],b),()=>box(k,'chat-'+label())))]);
  let bad=0;
  const firstDiff=(a,b)=>{const x=JSON.stringify(a),y=JSON.stringify(b);let i=0;while(x[i]===y[i]&&i<x.length)i++;return x.slice(Math.max(0,i-80),i+160)+' || GO '+y.slice(Math.max(0,i-80),i+160);};
  const same=(name,a,b)=>{try{assert.deepEqual(b,a);}catch{bad++;if(process.env.GITHUB_ACTIONS)console.log('::error::'+(name+' JS '+firstDiff(a,b)).replace(/[\r\n]/g,' '));console.log('DIFF '+name+'\n  JS '+JSON.stringify(a).slice(0,700)+'\n  GO '+JSON.stringify(b).slice(0,700));}};
  assert.equal(js.length,go.length);
  let safer=0;
  js.forEach((r,i)=>{
    // 의도한 차이: 장치 이름은 JS에서 '파일 없음', 코어에서 '특수 파일'로 거부합니다. 둘 다 읽지 않습니다.
    if(r.name==='read · 경로 NUL'&&process.platform==='win32'&&/ENOENT/.test(r.results[0].text)&&go[i].results[0].text==='ERROR: 링크 또는 특수 파일 차단'){safer++;return;}
    // 의도한 차이: 2.0.22는 이 패턴에서 작업 폴더의 상위 경로('../case')를 내보냅니다. 코어는 폴더 밖을 내보내지 않습니다.
    if(r.name==='glob {.,x}./*'&&r.results[0].text==='../case'&&go[i].results[0].text==='No files matched'){safer++;return;}
    same(r.name,r,go[i]);
  });
  cliJs.forEach((r,i)=>same('cli · '+r.name,r,cliGo[i]));
  appJs.forEach((r,i)=>same('desktop · '+r.name,r,appGo[i]));
  talk[0].forEach((r,i)=>same('chat · '+r.name,r,talk[1][i]));
  const core=execFileSync(path.join(root,'bin',`ollacode-core-${process.platform}-${process.arch}${process.platform==='win32'?'.exe':''}`),['-version'],{encoding:'utf8'}).trim();
  console.log(`${bad?'FAIL':'PASS'} 차등 비교 · 도구 ${js.length} · 대화 ${talk[0].length} · 외부 CLI ${cliJs.length} · 데스크톱 ${hasBridge?appJs.length:'미실행(ollacode.mjs 없음)'} · 차이 ${bad} · 의도한 차이 ${safer} · 기준 ${BASELINE} · 코어 ${core}`);
  if(process.argv.includes('--save'))fs.writeFileSync(path.join(here,`baseline-${process.platform}.json`),JSON.stringify({baseline:BASELINE,node:process.version,tools:js,chat:talk[0],cli:cliJs,desktop:appJs},null,1)
    .replace(/[^'"\s]*ollacode-diff-[^'"\s…]*/g,'<TMP>')
    .replace(/(?:[A-Z]:[\\/]+Users|\/Users|\/home)[\\/][^'"\s…]*/g,'<TMP>')+'\n');
  if(bad)process.exitCode=1;
}catch(e){
  if(process.env.GITHUB_ACTIONS)console.log('::error::'+String(e.stack).slice(0,1500).replace(/\r?\n/g,'%0A'));
  throw e;
}finally{
  fs.rmSync(path.join(tmp,'baseline','node_modules'),{force:true,recursive:false});
  // 정리 실패가 검사 결과를 가리지 않게 합니다.
  try{fs.rmSync(tmp,{recursive:true,force:true,maxRetries:5});}catch(e){console.error('임시 폴더 정리 실패 · '+tmp+' · '+e.code);}
}
