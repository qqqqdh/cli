import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';
const bin=fileURLToPath(new URL('../bin/ollacode.js',import.meta.url));
const home=fs.mkdtempSync(path.join(os.tmpdir(),'olla-road-'));
process.env.HOME=process.env.USERPROFILE=home;
process.once('exit',()=>fs.rmSync(home,{recursive:true,force:true}));
test('1.0.2 collaboration help runs offline and documents MCP compatibility',()=>{
  const help=execFileSync(process.execPath,[bin,'collab'],{cwd:home,encoding:'utf8'});
  for(const word of ['duo-mcp','/duo','/trio','/team'])assert.ok(help.includes(word));
});
const {costs,compactTools,savings}=await import('../src/economy.js');
test('1.1 totals use only configured rates and do not double charge cache',()=>{
  const s=costs([{calls:[{provider:'a',input:1000,cached:800,output:100},{provider:'b',input:1,output:2}]}],{a:{input:2,cached:1,output:4}});
  assert.ok(s.includes('$0.001600'));assert.match(s,/금액 미산정/);
});
test('1.1 compression keeps active results, diagnostics and history',()=>{
  const m={role:'tool',content:'x'.repeat(4000)};
  const all=[m,{...m,content:'error '+m.content},{role:'user',content:'now'},m];
  const small=compactTools(all);
  assert.ok(savings(all,small)>900);
  assert.equal(small[1],all[1]);assert.equal(small[3],m);assert.equal(m.content.length,4000);
});
const {planTeam,executePlan}=await import('../src/planner.js');
test('1.2 dependencies, circular plans and failed upstream tasks',async()=>{
  const plan={claude:{task:'A',after:['codex']},codex:{task:'B',after:[]},antigravity:{task:'C',after:[]}};
  const build=()=>planTeam('goal',home,async()=>({text:JSON.stringify(plan)}),null,{});
  const started=[];
  const result=await executePlan(await build(),async n=>{started.push(n);if(n==='codex') throw Error('blocked');});
  assert.equal(result.filter(x=>x.status==='rejected').length,2);
  assert.deepEqual(started,['codex','antigravity']);
  plan.codex.after=['claude'];
  await assert.rejects(build(),/순환/);
});
test('1.2 one goal leads to three worktrees with review and shared report',async()=>{
  const root=fs.mkdtempSync(path.join(home,'auto-'));
  const git=(...args)=>execFileSync('git',args,{cwd:root,encoding:'utf8'});
  git('init','-q');git('-c','user.name=fixture','-c','user.email=x@example.org','commit','--allow-empty','-qm','base');
  const {team}=await import('../src/team.js');
  const models={claude:{model:'sonnet',effort:'high'},codex:{model:'gpt-test',effort:'low'},antigravity:{model:'neo-medium',effort:'medium'}};
  const calls=[];
  const run=async(name,{cwd,prompt,access,model,effort})=>{
    assert.deepEqual({model,effort},models[name]);
    calls.push([name,access]);
    if(access==='read')return {text:name==='claude'?JSON.stringify({claude:{task:'a',after:[]},codex:{task:'b',after:['claude']},antigravity:{task:'c',after:[]}}):'TEAM_APPROVED'};
    if(name==='codex')assert.match(prompt,/API signature/);
    fs.writeFileSync(path.join(cwd,name),'ok\n');
    return {text:'API signature\nTEAM_OK'};
  };
  const confirm=async(title,diff,detail)=>{
    for(const [name,{model,effort}] of Object.entries(models))
      assert.ok(detail.some(line=>line.includes(name)&&line.includes(model)&&line.includes(effort)));
    return true;
  };
  const result=await team(root,'auto implement tags',{run,models,confirm});
  assert.equal(calls.length,5);
  assert.deepEqual(calls[0],['claude','read']);
  assert.deepEqual(calls.at(-1),['codex','read']);
  const shown=await team(root,'show '+result.slice(0,12));
  assert.match(shown,/통합 · 검토 · codex · gpt-test · 추론 low/);
  assert.match(shown,/편집 · antigravity · neo-medium · 추론 medium/);
  assert.match(result,/적용 대기/);
  assert.equal(git('status','--porcelain'),'');
});
const {editFile}=await import('../src/codeEditor.js');
const {cards}=await import('../src/dashboard.js');
const {Jobs}=await import('../src/desk.js');
test('1.3 search Korean, jump by line and save with keyboard',async()=>{
  const file=path.join(home,'test.js');fs.writeFileSync(file,'hello\n한글\nlast');
  const editor={cols:80,out:{rows:20},draw(){},clearRegion(){}};
  const done=editFile(editor,home,'test.js');
  const press=(name,s='',ctrl=false)=>editor.handler(s,{name,ctrl});
  press('f','',true);press('paste','한글');press('return');press('x','X');press('g','',true);press('3','3');press('return');press('y','Y');press('s','',true);press('escape');await done;
  assert.equal(fs.readFileSync(file,'utf8'),'hello\nX한글\nYlast');
});
test('1.3 bounded job records keep monotonic identifiers',async()=>{
  const jobs=new Jobs();
  for(let i=1;i<=65;i++)await jobs.get(jobs.start('task',async()=>{})).done;
  assert.equal(cards(home,jobs).length,50);assert.equal(jobs.get(65).state,'완료');
});
const {queue,work}=await import('../src/queue.js');
test('1.4 durable queue resumes only failed workers and cancels before dispatch',async()=>{
  const options={launch:async()=>{}};
  const id=await queue(home,'add check me',options);
  let calls=0;
  assert.equal(await work(home,id,async p=>{calls++;if(p==='claude')throw Error('offline');return {text:'done'};}),'실패');
  await queue(home,'resume '+id,options);
  await assert.rejects(queue(home,'resume '+id,options));
  assert.equal(await work(home,id,async()=>{calls++;return {text:'restored'};}),'완료');
  assert.equal(calls,4);
  assert.match(await queue(home,'show '+id),/restored/);
  const next=await queue(home,'add stop',options);
  await queue(home,'cancel '+next);
  assert.equal(await work(home,next,()=>{calls++;}),'취소');
  assert.equal(calls,4);
});
test('1.4 detached worker records unavailable providers after parent exits',async()=>{
  const dir=fs.mkdtempSync(path.join(home,'isolated-'));
  const env=Object.fromEntries(Object.entries(process.env).filter(([key])=>key.toLowerCase()!=='path'));
  env.PATH=dir;
  const id=execFileSync(process.execPath,[bin,'queue','add','offline'],{cwd:dir,env,encoding:'utf8',timeout:20000}).trim();
  assert.match(id,/^[a-f0-9]{12}$/);
  for(let i=0;i<150;i++){
    if((await queue(dir,'list')).includes('실패'))return;
    await new Promise(resolve=>setTimeout(resolve,100));
  }
  assert.fail(await queue(dir,'list'));
});
const {sandbox}=await import('../src/sandbox.js');
const {snapshot,mask,permit}=await import('../src/guard.js');
test('1.5 reject traversal, hidden paths, keys, binary, hardlinks and oversized files',()=>{
  const dir=fs.mkdtempSync(path.join(home,'guard-'));
  for(const file of ['../x','.env.local','secret.pem','C:/x','a:stream','a/../../b'])assert.throws(()=>snapshot(dir,'codex',file),/경로/);
  for(const data of [Buffer.alloc(1),Buffer.alloc(65537)]){
    fs.writeFileSync(path.join(dir,'a'),data);
    assert.throws(()=>snapshot(dir,'codex','a'));
  }
  fs.writeFileSync(path.join(dir,'a'),'abc');
  fs.linkSync(path.join(dir,'a'),path.join(dir,'b'));
  assert.throws(()=>snapshot(dir,'codex','b'));
});
test('1.5 apply user-only provider restrictions and mask explicit review',async()=>{
  const cfg=path.join(home,'.ollacode','config.json');
  fs.mkdirSync(path.dirname(cfg),{recursive:true});
  fs.writeFileSync(cfg,JSON.stringify({policies:{codex:{shell:false,edit:false,sandboxFiles:['ok.js']}}}));
  try{
    assert.throws(()=>permit('codex','shell'));
    assert.throws(()=>permit('codex','edit'));
    assert.throws(()=>snapshot(home,'codex','bad'),/허용 목록/);
    fs.writeFileSync(path.join(home,'ok.js'),'api_key="123456789"\n한글');
    assert.equal(await sandbox(home,['codex','ok.js','password=abcdefghi'],null,async(p,{prompt,access})=>{
      assert.equal(access,'model');assert.match(prompt,/한글/);assert.doesNotMatch(prompt,/123456789|abcdefghi/);
      return {text:'ok'};
    }),'ok');
    assert.doesNotMatch(mask('-----BEGIN PRIVATE KEY-----\ncontent\n-----END PRIVATE KEY-----'),/content/);
  }finally{fs.unlinkSync(cfg);}
});
test('2.0 CLI exposes the release commands and queue listing works offline',async()=>{
  const run=(...args)=>execFileSync(process.execPath,[bin,...args],{cwd:home,encoding:'utf8'});
  const help=run('--help');
  for(const cmd of ['sandbox','queue','collab'])assert.ok(help.includes(cmd));
  assert.match(run('queue','list'),/완료|작업 없음/);
});
const {Live}=await import('../src/live.js');
test('2.0.1 live reuses process, streams deltas and stops on abort',async()=>{
  const fake=path.join(home,'mock.cjs');
  fs.writeFileSync(fake,"require('readline').createInterface({input:process.stdin}).on('line',line=>{if(line.includes('hang'))return;for(const text of ['가','나']) console.log(JSON.stringify({type:'stream_event',event:{delta:{type:'text_delta',text}}}));console.log(JSON.stringify({type:'result',result:'가나'}))})");
  const live=new Live('claude',null,[process.execPath,fake]);
  try{
    const chunks=[];assert.equal(await live.ask('hi',c=>chunks.push(c)),'가나');
    assert.deepEqual(chunks,['가','나']);const pid=live.child.pid;
    await live.ask('next',()=>{});assert.equal(live.child.pid,pid);
    const ac=new AbortController(),waiting=live.ask('hang',()=>{},ac.signal);
    ac.abort();await assert.rejects(waiting);assert.equal(live.child,null);
  }finally{live.close();}
});
const {serve,service}=await import('../src/service.js');
const {verifyLoop}=await import('../src/verify.js');
const {restrictTool}=await import('../src/guard.js');
test('2.0.2 restrict file traversal, shell and MCP',()=>{
  for(const [name,file] of [['read_file','../out'],['write_file','.env'],['run_shell','x'],['mcp_call_tool','x']])
    assert.throws(()=>restrictTool(home,name,{path:file}));
  restrictTool(home,'write_file',{path:'src/new.js'});
});
test('2.0.2 service shares followup and preserves status after stop',async()=>{
  const key=await service(home,'submit a | b | c');
  await service(home,'send '+key+' extra');
  await serve(home,{},async(cwd,task,o)=>{
    assert.equal(o.messages().trim(),'extra');
    assert.equal(task,'start a | b | c');
    o.report('ok');await service(home,'stop');
  },3000);
  assert.match(await service(home,'show '+key),/검토 완료/);
});
test('2.0.2 real Node failure, correction and retest',async()=>{
  const root=fs.mkdtempSync(path.join(home,'validate-'));
  fs.writeFileSync(path.join(root,'one.test.cjs'),"require('node:assert/strict').equal(require('./value.cjs'),2)");
  const file=path.join(root,'value.cjs');fs.writeFileSync(file,'module.exports=1');
  const result=await verifyLoop(root,'one.test.cjs',new AbortController().signal,async()=>fs.writeFileSync(file,'module.exports=2'));
  assert.equal(result.ok,true,result.log);assert.equal(result.repairs,1);
});
test('2.0.2 shared code, dependency ordering, cross review and retry',async()=>{
  const {team}=await import('../src/team.js');
  const root=fs.mkdtempSync(path.join(home,'handoff-'));
  const git=(...a)=>execFileSync('git',a,{cwd:root,encoding:'utf8'});
  git('init','-q');git('-c','user.name=test','-c','user.email=test@example.org','commit','--allow-empty','-qm','start');
  let cross=false,patch=false,retry=false;
  const run=async(name,{cwd,prompt,access})=>{
    if(access==='read'){
      if(name==='claude')return {text:JSON.stringify({claude:{task:'a',after:[]},codex:{task:'b',after:['claude']},antigravity:{task:'c',after:[]}})};
      if(prompt.includes('Peer question:')){cross=true;return {text:'fine'};}
      assert.match(prompt,/Staged diff/);return {text:'TEAM_APPROVED'};
    }
    if(name==='antigravity')throw Error('fixture offline');
    if(path.basename(cwd)==='antigravity')retry=true;
    if(name==='codex'){assert.match(prompt,/actualAPI/);patch=true;}
    fs.writeFileSync(path.join(cwd,path.basename(cwd)),'actualAPI\n');
    return {text:path.basename(cwd)==='claude'?'@codex check this\nTEAM_OK':'TEAM_OK'};
  };
  await team(root,'auto create',{run,fallback:true,confirm:async()=>true});
  assert.ok(cross&&patch&&retry);
});
test('2.0.3 authenticate package and reject wrong key, digest and malformed channel',async()=>{
  const {authenticate,update}=await import('../src/update.js');
  const {generateKeyPairSync,createHash,sign}=await import('node:crypto');
  const pair=generateKeyPairSync('ed25519'),bytes=Buffer.from('fixture');
  const key=pair.publicKey.export({type:'spki',format:'pem'});
  const hash=createHash('sha256').update(bytes).digest('hex');
  const signature=sign(null,bytes,pair.privateKey).toString('base64');
  authenticate(bytes,hash,key,signature);
  assert.throws(()=>authenticate(bytes,'0'.repeat(64),key,signature));
  assert.throws(()=>authenticate(bytes,hash,key,'bad'));
  assert.throws(()=>update(['install',bin,'bad']));
  assert.match(update(),/자동 업데이트 꺼짐/);
});
test('2.0.3 verification requires explicit test file and blocks changes after validation',async()=>{
  const {team}=await import('../src/team.js');
  const {storage}=await import('../src/trust.js');
  const root=fs.mkdtempSync(path.join(home,'gated-'));
  const git=(...a)=>execFileSync('git',a,{cwd:root,encoding:'utf8'});
  git('init','-q');
  fs.writeFileSync(path.join(root,'check.mjs'),"import assert from 'node:assert/strict';assert.equal(1,1);\n");
  git('add','.');git('-c','user.name=test','-c','user.email=test@example.org','commit','-qm','base');
  const options={confirm:async()=>true,run:async(name,{access,cwd})=>{
    if(access==='read')return {text:'TEAM_APPROVED'};
    fs.writeFileSync(path.join(cwd,name),'test\n');
    return {text:'TEAM_OK'};
  }};
  const id=(await team(root,'start a | b | c',options)).slice(0,12);
  await assert.rejects(team(root,'verify '+id,options),/파일이 필요/);
  assert.match(await team(root,'verify '+id+' check.mjs',options),/적용 대기/);
  fs.writeFileSync(path.join(storage(root,'teams'),id,'merged','claude'),'other\n');
  await assert.rejects(team(root,'apply '+id,options),/재검증/);
});
test('2.0.4 nested projects are indexed and truncation is visible',async()=>{
  const {FileIndex}=await import('../src/files.js');
  const {inspectProject}=await import('../src/scale.js');
  const root=fs.mkdtempSync(path.join(home,'large-'));
  const dir=path.join(root,...Array(15).fill('x'));fs.mkdirSync(dir,{recursive:true});
  fs.writeFileSync(path.join(dir,'deep.go'),'package x');
  assert.equal(inspectProject(root).files,1);
  const idx=new FileIndex(root,5);
  assert.equal(idx.list().length,5);assert.equal(idx.truncated,true);
});
test('2.0.5 team mailbox delivers during work and deduplicates',async()=>{
  const {mailbox,post}=await import('../src/mailbox.js');
  const {storage}=await import('../src/trust.js');
  const id='abababab-123',dir=path.join(storage(home,'teams'),id);
  for(const p of ['claude','codex','antigravity'])fs.mkdirSync(path.join(dir,p),{recursive:true});
  fs.writeFileSync(path.join(dir,'state.json'),JSON.stringify({status:'작업 중'}));
  const room=mailbox(dir,id,()=>{});
  try{
    fs.writeFileSync(path.join(dir,'claude',room.prefix+'.outbox'),'@codex API v2\n');
    post(home,id,'all','공통 알림');
    room.sync();room.sync();
    assert.equal(room.history.length,2);
    assert.match(fs.readFileSync(path.join(dir,'codex',room.prefix+'.inbox'),'utf8'),/API v2/);
    assert.doesNotMatch(fs.readFileSync(path.join(dir,'antigravity',room.prefix+'.inbox'),'utf8'),/API v2/);
    assert.throws(()=>post(home,id,'../','x'));
  }finally{room.close();}
});
test('2.0.6 stream only answers, preserve escaped content, send deltas and reset context',async()=>{
  const {EditSession,answerStream}=await import('../src/editSession.js');
  let out='';
  const send=answerStream(s=>out+=s);
  for(const c of JSON.stringify({answer:'hi\n한글🙂"'}))send(c);
  assert.equal(out,'hi\n한글🙂"');
  answerStream(s=>assert.fail(s))('{"tool":"run_shell","arguments":{"answer":"no"}}');
  const calls=[];
  const fake={close(){this.child=null},async ask(prompt,show){this.child={};calls.push(prompt);show('{"answer":"OK"}');return '{"answer":"OK"}';}};
  const session=new EditSession('claude',null,fake);
  const first=[{role:'user',content:'long initial request'}];
  await session.request(first,[],'',()=>{});
  await session.request([...first,{role:'assistant',content:'OK'},{role:'user',content:'next'}],[],'',()=>{});
  assert.doesNotMatch(calls[1],/long initial/);
  await session.request([{role:'user',content:'changed'}],[],'',()=>{});
  assert.doesNotMatch(calls[2],/additionalMessages/);
});
test('2.0.7 docker test configuration and untracked refusal do not run host code',async()=>{
  const {dockerArgs,isolated}=await import('../src/isolate.js');
  const args=dockerArgs(home,'test.js','test');
  for(const flag of ['--network=none','--cap-drop=ALL','--user=65534:65534','--read-only','--pull=never'])assert.ok(args.includes(flag));
  const dir=fs.mkdtempSync(path.join(home,'container-'));
  execFileSync('git',['init','-q'],{cwd:dir});
  fs.writeFileSync(path.join(dir,'untracked.js'),'process.exit(1)');
  await assert.rejects(isolated(dir,'untracked.js'),/Git/);
});
test('2.0.7 login registration roundtrip in temp only, retain modified files',async()=>{
  const {startupEntry,startup}=await import('../src/autostart.js');
  for(const platform of ['win32','linux','darwin']){
    const entry=startupEntry(home,platform,home,home);
    assert.match(entry.text,/service-login/);
    assert.match(startup(home,'on',entry),/ON/);
    assert.match(startup(home,'off',entry),/OFF/);
    fs.writeFileSync(entry.file,'other');
    assert.throws(()=>startup(home,'off',entry),/변경/);
    assert.equal(fs.readFileSync(entry.file,'utf8'),'other');
  }
});
test('2.0.8 remote update requires exact origin, stable tag and digest',async()=>{
  const {selectRelease}=await import('../src/channel.js');
  const name='ollama-agent-cli-2.0.8.tgz';
  const asset={name,browser_download_url:'https://github.com/qqqqdh/cli/releases/download/v2.0.8/'+name,size:250,digest:'sha256:'+'f'.repeat(64)};
  const data={assets:[asset],tag_name:'v2.0.8'};
  assert.equal(selectRelease(data).version,'2.0.8');
  for(const overrides of [{draft:true},{prerelease:true},{tag_name:'v2.0.8-rc'},{assets:[{...asset,digest:'invalid'}]},{assets:[{...asset,browser_download_url:'https://example.com/other'}]}])
    assert.throws(()=>selectRelease({...data,...overrides}));
});
test('2.0.9 Git registration completes one metadata directory at a time',async()=>{
  const {registerWorktrees}=await import('../src/team.js');
  let busy=false; const done=[];
  await registerWorktrees(async name=>{
    assert.equal(busy,false);busy=true;
    await new Promise(resolve=>setImmediate(resolve));done.push(name);busy=false;
  },new AbortController().signal);
  assert.deepEqual(done,['claude','codex','antigravity','merged']);
  const ac=new AbortController();
  let count=0;
  await assert.rejects(registerWorktrees(async()=>{count++;ac.abort()},ac.signal),{name:'AbortError'});
  assert.equal(count,1);
});
test('2.0.10 shared Git writes serialize, propagate errors and respect cancellation',async()=>{
  const {patchQueue}=await import('../src/team.js');
  const ac=new AbortController(),events=[];
  const stage=patchQueue(async i=>{
    events.push(i);
    await new Promise(resolve=>setImmediate(resolve));
    events.push(-i);
    if(i===1)throw Error('locked');
    if(i===2)ac.abort();
    return i;
  },ac.signal);
  const [a,b,c]=await Promise.allSettled([stage(1),stage(2),stage(3)]);
  assert.deepEqual(events,[1,-1,2,-2]);
  assert.equal(a.reason.message,'locked');
  assert.equal(b.value,2);
  assert.equal(c.reason.name,'AbortError');
});
test('2.0.13 restart dispatches an interrupted queued task once',async()=>{
 const {storage}=await import('../src/trust.js');
 const dir=fs.mkdtempSync(path.join(home,'restart-'));
 const id=await service(dir,'submit a | b | c');
 const f=path.join(storage(dir,'service'),id+'.json');
 fs.writeFileSync(f,JSON.stringify({...JSON.parse(fs.readFileSync(f)),state:'진행'}));
 let runs=0;
 await serve(dir,{},async()=>{runs++;await service(dir,'stop');},3000);
 assert.equal(runs,1);
 assert.equal(JSON.parse(fs.readFileSync(f)).recovered,true);
});
