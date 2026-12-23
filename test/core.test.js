import {test,after} from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {createInterface} from 'node:readline';
import {createRequire} from 'node:module';
import {setTimeout as wait} from 'node:timers/promises';
import {Core,corePath} from '../src/core.js';
import {VERSION} from '../src/help.js';

// ajv comes with the MCP SDK.
const Ajv=createRequire(createRequire(import.meta.url).resolve('@modelcontextprotocol/sdk/client'))('ajv');
const validate=new (Ajv.default??Ajv)({strict:false}).compile(JSON.parse(fs.readFileSync(new URL('../contract/messages.schema.json',import.meta.url))));
const check=(m,ok=true)=>assert.equal(validate(m),ok,JSON.stringify(m)+JSON.stringify(validate.errors));
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'core-'));
fs.writeFileSync(path.join(dir,'sample.txt'),'한글\r\nb');
after(()=>fs.rmSync(dir,{recursive:true,force:true}));
const make=(t,o={})=>{const c=new Core({...o,args:['--test-tools',...(o.args??[])]});t.after(()=>c.close());return c;};
const probe=(c,label='x',o={})=>c.call('approval_probe',{label,...o.args},{cwd:dir,...o});

function subset(got,want){
  if(want===null)return got==null;
  if(typeof want!=='object')return got===want;
  return got!=null&&Object.entries(want).every(([k,v])=>subset(got[k],v));
}
test('contract examples replay against the real binary and match the schema',async t=>{
  for(const c of JSON.parse(fs.readFileSync(new URL('../contract/examples.json',import.meta.url)))){
    const child=spawn(corePath(),['--test-tools'],{windowsHide:true});
    t.after(()=>child.kill()); // a failed step must not keep the test alive
    const lines=createInterface({input:child.stdout})[Symbol.asyncIterator]();
    const vars={$cwd:dir,$version:VERSION};
    const fill=v=>typeof v==='string'?vars[v]??v:Array.isArray(v)?v.map(fill):v&&typeof v==='object'?Object.fromEntries(Object.entries(v).map(([k,x])=>[k,fill(x)])):v;
    const next=async()=>{const m=JSON.parse((await lines.next()).value);check(m);return m;};
    const send=(m,ok)=>{m={jsonrpc:'2.0',...fill(m)};check(m,ok);child.stdin.write(JSON.stringify(m)+'\n');};
    if(!c.raw){send({id:1,method:'initialize',params:{protocolVersion:1,clientVersion:'$version'}});assert.equal((await next()).result.coreVersion,VERSION);}
    for(const step of c.steps){
      send(step.send,!step.invalid);
      const left=[...step.expect];
      while(left.length){
        const got=await next();
        if(got.result?.planId)vars.$plan=got.result.planId;
        const i=left.findIndex((w,j)=>(step.unordered||j===0)&&subset(got,fill(w)));
        assert.ok(i>=0,c.name+' '+JSON.stringify(got));
        left.splice(i,1);
      }
    }
    child.stdin.end();
    await new Promise(r=>child.once('close',r));
  }
});
test('read_file never asks and concurrent answers stay apart',async t=>{
  let asked=0;
  const events=[],c=make(t,{confirm:()=>{asked++;},onEvent:e=>events.push(e)});
  for(let i=0;i<60;i++)fs.writeFileSync(path.join(dir,'f'+i),'본문 '+i+'\n'.repeat(i));
  const out=await Promise.all(Array.from({length:60},(_,i)=>c.call('read_file',{path:'f'+i,limit:1},{cwd:dir})));
  out.forEach((s,i)=>assert.equal(s.split('\n')[0],'    1\t본문 '+i));
  assert.equal(asked,0);
  const runs=Map.groupBy(events,e=>e.runId);
  assert.equal(runs.size,60);
  for(const list of runs.values())assert.deepEqual(list.map(e=>[e.seq,e.type]),[[1,'tool:start'],[2,'tool:end']]);
});
test('approval: allow once, refuse, broken dialog and no handler',async t=>{
  const answers=[{allow:true},{allow:false,reason:'아니오'},{allow:'yes'}];
  const c=make(t,{confirm:async()=>{if(!answers.length)throw Error('dialog');return answers.shift();}});
  assert.equal(await probe(c),'probe 1 x');
  for(let i=0;i<3;i++)await assert.rejects(probe(c),{code:'DENIED'});
  await assert.rejects(probe(make(t)),{code:'DENIED'});
  const p=await c.plan('approval_probe',{label:'x'},{cwd:dir});
  c.confirm=()=>({allow:true});
  const both=await Promise.allSettled([c.run(p.planId),c.run(p.planId)]);
  assert.deepEqual(both.map(r=>r.status),['fulfilled','rejected']);
  assert.equal(both[0].value.text,'probe 2 x');
});
test('cancelling while a question is open ignores the late yes',async t=>{
  const ac=new AbortController();
  let answer,opened;
  const open=new Promise(r=>opened=r);
  const c=make(t,{confirm:()=>new Promise(r=>{answer=r;opened();})});
  const job=probe(c,'x',{signal:ac.signal});
  await open;ac.abort();
  await assert.rejects(job,{name:'AbortError'});
  answer({allow:true});await wait(100);
  c.confirm=()=>({allow:true});
  assert.equal(await probe(c),'probe 1 x');
  const {runId}=await c.plan('approval_probe',{label:'x'},{cwd:dir});
  assert.equal((await c.cancel(runId)).cancelled,1);
  assert.equal((await c.cancel(runId)).cancelled,0);
});
test('expired and foreign plans do not run',async t=>{
  const c=make(t,{args:['--plan-ttl=80ms'],confirm:()=>({allow:true})});
  const p=await c.plan('approval_probe',{label:'x'},{cwd:dir});
  await wait(150);
  await assert.rejects(c.run(p.planId),{code:'PLAN_INVALID'});
  const q=await c.plan('read_file',{path:'sample.txt'},{cwd:dir});
  c.session='other';
  await assert.rejects(c.run(q.planId),{code:'PLAN_INVALID'});
});
test('a killed core fails the call, is not replayed, and a new call starts fresh',async t=>{
  let asked=0,opened;
  const open=new Promise(r=>opened=r);
  const c=make(t,{confirm:()=>{asked++;opened();return new Promise(()=>{});}});
  const jobs=[probe(c),probe(c)].map(p=>assert.rejects(p,{code:'CORE_LOST'}));
  await open;
  const first=c.child;first.kill('SIGKILL');
  await Promise.all(jobs);
  await wait(150);
  assert.ok(asked<=2);assert.equal(c.child,null);
  assert.match(await c.call('read_file',{path:'sample.txt'},{cwd:dir}),/한글/);
  assert.notEqual(c.child.pid,first.pid);
});
test('missing, mismatched and garbage cores are diagnosed before any work',async t=>{
  await assert.rejects(make(t,{file:path.join(dir,'none.exe')}).start(),{code:'CORE_MISSING'});
  await assert.rejects(make(t,{version:'9.9.9'}).start(),e=>e.code==='CORE_VERSION'&&/불일치/.test(e.message));
  const bad=new Core({file:process.execPath,args:['-e','console.log("hello");setTimeout(()=>{},5000)']});
  await assert.rejects(bad.start(),{code:'CORE_LOST'});
});
test('an unanswered request times out and closes the connection',async t=>{
  const c=make(t,{confirm:()=>({allow:true})});
  const p=await c.plan('approval_probe',{label:'x',delay_ms:5000},{cwd:dir});
  await assert.rejects(c.run(p.planId,200),{code:'CORE_TIMEOUT'});
  assert.equal(c.child,null);
});
test('an idle core does not keep Node alive and leaves with it',async()=>{
  const url=new URL('../src/core.js',import.meta.url).href;
  const child=spawn(process.execPath,['--input-type=module','-e',
    `import {Core} from ${JSON.stringify(url)};const c=await new Core().start();console.log(c.child.pid)`],{windowsHide:true,stdio:['ignore','pipe','inherit']});
  let out='';child.stdout.on('data',b=>out+=b);
  assert.equal(await new Promise(r=>child.once('close',r)),0);
  const pid=Number(out);assert.ok(pid>0);
  for(let i=0;i<30;i++){try{process.kill(pid,0);}catch{return;}await wait(100);}
  assert.fail('코어가 남아 있음 '+pid);
});
