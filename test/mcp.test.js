// The path from the agent through the Go core to a real MCP server process.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {test,after} from 'node:test';
import {setTimeout as wait} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';
const home=fs.realpathSync.native(fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-mcp-')));
process.env.HOME=process.env.USERPROFILE=home; // before the core starts and config.js is read
process.env.MCP_TEST_SECRET='secret';
const [{Agent},{DEFAULT_CONFIG},{McpManager},{core}]=await Promise.all(['agent','config','mcp','core'].map(n=>import(`../src/${n}.js`)));
after(async()=>{core().close();await fs.promises.rm(home,{recursive:true,force:true,maxRetries:8,retryDelay:100});});

const until=async(what,ok)=>{for(let i=0;i<200;i++){if(await ok())return;await wait(25);}assert.fail(what);};
const alive=pid=>{try{process.kill(pid,0);return true;}catch{return false;}};
let count=0;
/** An agent with one server. answers: what the user says, in order; none means a question is a failure. */
function setup(t,{mode='ask',restricted=false,answers=[],flags=[],env}={}){
  const log=path.join(home,'log'+ ++count),asked=[],seen=[];
  const mcp=new McpManager(DEFAULT_CONFIG);
  const def={command:process.execPath,args:[fileURLToPath(new URL('./mcp-fake.mjs',import.meta.url)),log,...flags],...(env?{env}:{})};
  const agent=new Agent({cwd:home,mcp,mcpServers:['s'],config:{...structuredClone(DEFAULT_CONFIG),permissionMode:mode,restricted,showStats:false},
    onEvent:()=>{},skills:{list:()=>[],suggest:()=>[]},ui:{confirm:async q=>{
      asked.push([q.label,q.preview]);
      assert.ok(answers.length,'예상하지 않은 승인 질문');
      const a=answers.shift();return typeof a==='function'?a():a;
    }}});
  agent.capabilities=['completion','tools'];
  t.after(()=>mcp.closeAll());
  const ready=mcp.registerAll({s:def},(name,s)=>seen.push([name,s.status]));
  const lines=()=>fs.existsSync(log)?fs.readFileSync(log,'utf8').trim().split('\n'):[];
  const run=(name,args={},signal=new AbortController().signal)=>agent.executeTool(name,args,agent.buildTools().handlers,signal);
  return {agent,mcp,log,def,asked,seen,ready,run,lines,calls:()=>lines().filter(l=>l.startsWith('call')),pid:()=>Number(lines().findLast(l=>l.startsWith('start')).split(' ')[1])};
}
const routed=(tool,args={})=>['mcp_call_tool',{name:'s/'+tool,arguments:args}];

test('a server starts on demand, in the project folder and without the secrets of the user',async t=>{
  const f=setup(t,{mode:'auto',env:{OWN:'1'}});await f.ready;
  assert.deepEqual([f.lines(),f.mcp.servers.get('s').status,f.mcp.uncatalogued()],[[],'idle',['s']]);
  assert.match((await f.run('mcp_search_tools',{query:'look'})).text,/^s\/lookup: Look up lookup/);
  assert.deepEqual([f.seen,f.mcp.modeOf('s'),f.mcp.directTools().length],[[['s','connected']],'direct',3]);
  const r=await f.run(...routed('where'));
  assert.deepEqual([r.isError,JSON.parse(r.text)],[false,{cwd:process.cwd(),secret:null,own:'1'}]);
  assert.equal(JSON.parse((await f.run('mcp__s__where')).text).own,'1');
  fs.writeFileSync(f.log+'.fail','');
  assert.deepEqual(await f.run('mcp__s__lookup'),{text:'ERROR: example text',isError:true});
  await f.mcp.stop('s');
  assert.deepEqual([f.mcp.servers.get('s').status,f.mcp.resolve('s/lookup').tool.name,f.mcp.directTools()],['idle','lookup',[]]);
  await until('서버가 남아 있음',()=>!alive(f.pid()));
  // Another program finds the tools in the stored list without starting the server.
  await f.mcp.closeAll();const n=f.lines().length;
  const g=new McpManager(DEFAULT_CONFIG);t.after(()=>g.closeAll());
  await g.registerAll({s:f.def});
  assert.deepEqual([g.search('lookup')[0].server,f.lines().length],['s',n]);
});
test('every call is judged by the core: readOnlyHint is ignored and a refusal never reaches the server',async t=>{
  const f=setup(t,{answers:[{allow:false,reason:'아니오'},{allow:true},{allow:true,always:true},{allow:true},{allow:false}]});
  await f.ready;await f.mcp.ensure('s');
  const no=await f.run('mcp__s__lookup',{q:1});
  assert.ok(no.isError);assert.match(no.text,/denied.*아니오/);assert.deepEqual(f.calls(),[]);
  assert.equal((await f.run('mcp__s__lookup',{q:1})).isError,false);
  await f.run(...routed('lookup',{q:1}));
  await f.run(...routed('lookup',{q:1})); // remembered
  await f.run(...routed('lookup',{q:2}));
  await f.run('mcp__s__lookup',{q:1}); // the same tool under another name was not approved
  assert.deepEqual(f.asked,[['mcp__s__lookup','{"q":1}'],['mcp__s__lookup','{"q":1}'],['s/lookup','{"q":1}'],['s/lookup','{"q":2}'],['mcp__s__lookup','{"q":1}']]);
  assert.deepEqual(f.calls(),['{"q":1}','{"q":1}','{"q":1}','{"q":2}'].map(a=>'call lookup '+a));
});
test('acceptEdits still asks, and a policy or restricted mode refuses without starting the server',async t=>{
  const f=setup(t,{mode:'acceptEdits',answers:[{allow:false}]});
  await f.ready;
  const call={server:'s',tool:'lookup',args:{},direct:true};
  const at=o=>f.mcp.plan(call,{cwd:home,provider:'ollama',mode:'auto',...o});
  assert.equal((await at({mode:'acceptEdits'})).decision,'ask');
  assert.equal((await at({})).decision,'allow');
  const limited=await at({restricted:true});
  assert.deepEqual([limited.decision,limited.stage,limited.planId],['deny','policy',undefined]);
  const file=path.join(home,'.ollacode','config.json');
  fs.mkdirSync(path.dirname(file),{recursive:true});fs.writeFileSync(file,'{"policies":{"ollama":{"mcp":false}}}');
  t.after(()=>fs.rmSync(file,{force:true}));
  assert.match((await at({})).reason,/사용자 정책으로 차단/);
  assert.deepEqual(f.lines(),[]);
});
test('a policy that changes while the question is open stops the call',async t=>{
  const file=path.join(home,'.ollacode','config.json');
  const f=setup(t,{answers:[()=>{fs.writeFileSync(file,'{"policies":{"ollama":{"mcp":false}}}');return {allow:true};}]});
  t.after(()=>fs.rmSync(file,{force:true}));
  await f.ready;await f.mcp.ensure('s');
  const r=await f.run('mcp__s__lookup');
  assert.ok(r.isError);assert.match(r.text,/사용자 정책으로 차단/);assert.deepEqual(f.calls(),[]);
});
test('cancelling an open question ignores the late yes',async t=>{
  let answer,opened;const open=new Promise(r=>opened=r),ac=new AbortController();
  const f=setup(t,{answers:[()=>new Promise(r=>{answer=r;opened();})]});
  await f.ready;await f.mcp.ensure('s');
  const job=f.run('mcp__s__lookup',{},ac.signal);
  await open;ac.abort();answer({allow:true});
  assert.match((await job).text,/Interrupted by user/);
  await wait(200);assert.deepEqual(f.calls(),[]);
});
test('cancelling a running call tells the server, which stays usable',async t=>{
  const f=setup(t,{mode:'auto'}),ac=new AbortController();
  await f.ready;await f.mcp.ensure('s');const pid=f.pid();
  const job=f.run('mcp__s__wait',{},ac.signal);
  await until('호출이 전달되지 않음',()=>f.calls().length===1);
  const other=f.run('mcp__s__lookup'); // another call goes on
  ac.abort();
  assert.match((await job).text,/Interrupted by user/);
  assert.equal((await other).isError,false);
  await until('취소 알림 없음',()=>f.lines().includes('cancelled'));
  assert.equal((await f.run('mcp__s__lookup')).isError,false);
  assert.equal(f.pid(),pid);
});
test('cancelling while the server starts returns at once and does not make the call',async t=>{
  const f=setup(t,{mode:'auto',flags:['slow']}),ac=new AbortController();
  await f.ready;
  // The router resolves names from the tool list, so call the manager as the agent does.
  const plan=await f.mcp.plan({server:'s',tool:'lookup',args:{}},{cwd:home,mode:'auto'});
  const job=core().finish(plan,{signal:ac.signal});
  await until('시작하지 않음',()=>f.mcp.pending().length===1&&f.lines().length===1);
  const from=Date.now();ac.abort();
  await assert.rejects(job,{name:'AbortError'});
  assert.ok(Date.now()-from<1000);
  await until('연결이 이어지지 않음',()=>f.mcp.connected().length===1);
  assert.deepEqual(f.calls(),[]);
  assert.deepEqual(f.seen,[['s','connected']]);
});
test('a lost core fails the call once, takes its servers along and is replaced by the next call',async t=>{
  const f=setup(t,{mode:'auto'});
  await f.ready;await f.mcp.ensure('s');const pid=f.pid();
  const job=f.run('mcp__s__wait');
  await until('호출이 전달되지 않음',()=>f.calls().length===1);
  core().child.kill('SIGKILL');
  assert.match((await job).text,/Go 코어 연결 끊김/);
  assert.deepEqual([f.mcp.servers.get('s').status,f.mcp.directTools()],['idle',[]]);
  await until('서버가 남아 있음',()=>!alive(pid));
  assert.equal((await f.run(...routed('lookup'))).isError,false);
  assert.deepEqual(f.calls(),['call wait {}','call lookup {}']);
  assert.notEqual(f.pid(),pid);
});
test('a server that cannot start is reported once and by every call',async t=>{
  const f=setup(t,{mode:'auto'});await f.ready;
  f.mcp.register('bad',{command:'no-such-command-mcp'});
  await assert.rejects(f.mcp.ensure('bad'),/MCP 서버 'bad' 연결 실패: spawn no-such-command-mcp ENOENT/);
  assert.deepEqual(f.seen,[['bad','failed']]);
  assert.match(f.mcp.servers.get('bad').error,/ENOENT/);
  await assert.rejects(f.mcp.call('bad','x',{}),/연결 실패/);
  await f.mcp.disconnect('bad');
  await assert.rejects(f.mcp.call('bad','x',{}),/설정되어 있지 않습니다/);
});
test('unreadable arguments are an error for the model, not the end of the turn',async t=>{
  const f=setup(t,{mode:'auto'});
  await f.ready;await f.mcp.ensure('s');
  for(const args of ['{"q":','[1]',[1]]){
    const r=await f.run(...routed('lookup',args));
    assert.ok(r.isError);assert.match(r.text,/^ERROR: /);
  }
  assert.deepEqual(f.calls(),[]);
  assert.equal((await f.run(...routed('lookup','{"q":1}'))).isError,false);
  assert.deepEqual(f.calls(),['call lookup {"q":1}']);
});
test('a server that is replaced while the question is open is not called',async t=>{
  for(const [name,args] of [['mcp__s__lookup',{}],routed('lookup')]){
    let f;const other=path.join(home,'other'+ ++count);
    f=setup(t,{answers:[async()=>{
      f.mcp.register('s',{...f.def,args:[f.def.args[0],other]});await f.mcp.sync();
      return {allow:true,always:true};
    },{allow:false}]});
    await f.ready;await f.mcp.ensure('s');
    const r=await f.run(name,args);
    assert.ok(r.isError);assert.match(r.text,/설정이 바뀌어 호출하지 않았습니다/);
    assert.deepEqual([f.calls(),fs.existsSync(other)],[[],false]);
    await f.mcp.ensure('s');
    assert.match((await f.run(name,args)).text,/denied/); // asked again
    assert.equal(f.asked.length,2);
  }
});
