import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
const home=fs.mkdtempSync(path.join(os.tmpdir(),'olla-release-'));
process.env.HOME=process.env.USERPROFILE=home;
process.once('exit',()=>fs.rmSync(home,{recursive:true,force:true}));
const a=path.join(home,'한 글'), b=path.join(home,'other');
for(const cwd of [a,b])fs.mkdirSync(cwd);
const git=(cwd,...args)=>execFileSync('git',args,{cwd,encoding:'utf8',windowsHide:true}).trim();
const {loadConfig}=await import('../src/config.js');
const {trust}=await import('../src/trust.js');
const {checkpoint}=await import('../src/checkpoints.js');
const {saveSession,listSessions,newSession}=await import('../src/sessions.js');
test('0.6 project settings require trust and cannot raise permissions',()=>{
  fs.mkdirSync(path.join(a,'.ollacode'));
  const file=path.join(a,'.ollacode/config.json');
  fs.writeFileSync(file,JSON.stringify({permissionMode:'auto',model:'project'}));
  assert.notEqual(loadConfig(a).model,'project');
  trust(a,'allow');
  assert.equal(loadConfig(a).model,'project');
  assert.equal(loadConfig(a).permissionMode,'ask');
  fs.appendFileSync(file,' ');
  assert.notEqual(loadConfig(a).model,'project');
  trust(a,'revoke');
});
test('0.6 no cross-project resume',()=>{
  saveSession({...newSession(a,'m'),messages:[{role:'system'},{role:'user',content:'private'}]});
  assert.equal(listSessions(b).length,0);
  assert.equal(listSessions(a).length,1);
});
test('0.6 recover without overwriting current work or copying ignored files',()=>{
  git(b,'init','-q');
  fs.writeFileSync(path.join(b,'.gitignore'),'ignored');
  fs.writeFileSync(path.join(b,'ignored'),'secret');
  fs.writeFileSync(path.join(b,'file'),'old');
  const id=checkpoint(b,'save');
  fs.writeFileSync(path.join(b,'file'),'new');
  const out=checkpoint(b,'restore '+id);
  assert.equal(fs.readFileSync(path.join(out,'file'),'utf8'),'old');
  assert.equal(fs.readFileSync(path.join(b,'file'),'utf8'),'new');
  assert.ok(!fs.existsSync(path.join(out,'ignored')));
});
const {Jobs,gitPanel}=await import('../src/desk.js');
test('0.7 stage and unstage a single literal file, cancel by default',async()=>{
  const dir=fs.mkdtempSync(path.join(home,'git'));
  git(dir,'init','-q');
  fs.writeFileSync(path.join(dir,'a b'),'content');
  await gitPanel(dir,'stage a b');
  assert.equal(git(dir,'ls-files'),'');
  await gitPanel(dir,'stage a b',async()=>true);
  assert.equal(git(dir,'ls-files'),'a b');
  await gitPanel(dir,'unstage a b',async()=>true);
  assert.equal(git(dir,'ls-files'),'');
  assert.ok(fs.existsSync(path.join(dir,'a b')));
  await assert.rejects(gitPanel(dir,'stage ..'));
});
test('0.7 background results, cancellation and failure isolation',async()=>{
  const jobs=new Jobs();
  jobs.start('a',async(s,report)=>report('done'));
  jobs.start('b',async()=>{throw Error('bad');});
  jobs.start('c',s=>new Promise(r=>s.addEventListener('abort',r)));
  await new Promise(r=>setImmediate(r));
  await jobs.stop();
  assert.deepEqual(jobs.jobs.map(j=>j.state),['완료','실패','취소']);
  assert.equal(jobs.get(1).lines[0],'done');
});
const {route,uniqueResults}=await import('../src/routing.js');
const {budget,reserve,track,meter}=await import('../src/usage.js');
test('0.8 routing and deduplication keep original history',()=>{
  assert.deepEqual(['설계','테스트','구현','요약'].map(x=>route(x,'local').provider),['claude','antigravity','codex','ollama']);
  const m={role:'tool',tool_name:'read_file',content:'x'.repeat(2048)};
  assert.ok(uniqueResults([m,m])[1].content.length<100);
  assert.equal(m.content.length,2048);
});
test('0.8 budgets reserve concurrent calls, settle usage, reset each task',async()=>{
  budget(500);
  await track(a,'test',async()=>{
    const finish=reserve('ok');
    assert.throws(()=>reserve('pending'),/예산/);
    meter('codex','x',{input_tokens:450,output_tokens:100},finish);
    assert.throws(()=>reserve('next'),/예산/);
  });
  await track(a,'new',async()=>reserve('ok')());
  budget('off');
});
test('0.8 identical mentions only attach once',async()=>{
  const {expandMentions}=await import('../src/files.js');
  fs.writeFileSync(path.join(a,'x'),'example');
  assert.equal(expandMentions('@x @./x',a).blocks.length,1);
});
const {team}=await import('../src/team.js');
function repo(){
  const cwd=fs.mkdtempSync(path.join(home,'work-'));
  git(cwd,'init','-q');
  fs.writeFileSync(path.join(cwd,'example'),'base\n');
  git(cwd,'add','example');
  git(cwd,'-c','user.name=test','-c','user.email=test@example.org','commit','-qm','base');
  return cwd;
}
test('0.9 independent worktrees and gated patch application',async()=>{
  const root=repo(),seen=new Set();
  const opts={confirm:async()=>true,run:async(p,{cwd,access})=>{
    if(access==='read')return {text:'TEAM_APPROVED'};
    seen.add(cwd);
    fs.writeFileSync(path.join(cwd,p),p+'\n');
    return {text:'TEAM_OK'};
  }};
  const result=await team(root,'start design | code | tests',opts);
  const id=result.split(' ')[0];
  assert.equal(seen.size,3);
  assert.equal(git(root,'status','--porcelain'),'');
  assert.equal(await team(root,'apply '+id),'취소됨');
  fs.writeFileSync(path.join(root,'unexpected'),'dirty');
  await assert.rejects(team(root,'apply '+id,opts),/깨끗한/);
  fs.unlinkSync(path.join(root,'unexpected'));
  await team(root,'apply '+id,opts);
  for(const p of ['claude','codex','antigravity'])assert.ok(fs.existsSync(path.join(root,p)));
});
test('0.9 conflicts preserve the original and can be resolved before remaining patch',async()=>{
  const root=repo(),opts={confirm:async()=>true,run:async(p,{cwd})=>{
    fs.writeFileSync(path.join(cwd,p==='antigravity'?'third':'example'),p+'\n');
    return {text:'TEAM_OK'};
  }};
  await assert.rejects(team(root,'start a | b | c',opts),/통합 실패/);
  const id=(await team(root)).split(' ')[0];
  const merged=path.join((await import('../src/trust.js')).storage(root,'teams'),id,'merged');
  assert.equal(fs.readFileSync(path.join(root,'example'),'utf8'),'base\n');
  await assert.rejects(team(root,'apply '+id,opts));
  fs.writeFileSync(path.join(merged,'example'),'resolved\n');
  git(merged,'add','example');
  await team(root,'finish '+id,opts);
  await team(root,'apply '+id,opts);
  assert.ok(fs.existsSync(path.join(root,'third')));
});
test('1.0 reassignment, follow-up and review preserve the original',async()=>{
  const root=repo();
  const opts={confirm:async()=>true,run:async(name,{cwd,access})=>{
    if(access==='read')return {text:'TEAM_APPROVED'};
    if(name==='claude')throw Error('fixture failure');
    fs.writeFileSync(path.join(cwd,path.basename(cwd)),'ok\n');
    return {text:'TEAM_OK'};
  }};
  await assert.rejects(team(root,'start first | second | third',opts),/fixture failure/);
  const id=(await team(root)).split(' ')[0];
  await team(root,'reassign '+id+' claude codex repair',opts);
  await team(root,'finish '+id,opts);
  assert.match(await team(root,'review '+id,opts),/적용 대기/);
  assert.match(await team(root,'ask '+id+' claude verify',opts),/TEAM_APPROVED/);
  assert.equal(git(root,'status','--porcelain'),'');
});
test('1.0 project instructions load only with trust',async()=>{
  const {Agent}=await import('../src/agent.js');
  fs.writeFileSync(path.join(a,'AGENTS.md'),'fixture-notes');
  const agent=new Agent({cwd:a,config:loadConfig(a),skills:{list:()=>[]},mcp:{}});
  assert.ok(!agent.sections().notes.includes('fixture-notes'));
  trust(a,'allow');
  assert.ok(agent.sections().notes.includes('fixture-notes'));
});

test('team recovers an agy command denial once and blocks unreviewed edits',async()=>{
  const root=repo();
  let attempts=0;
  const opts={confirm:async()=>true,run:async(name,{cwd,access,prompt})=>{
    if(access==='read')return {text:'TEAM_APPROVED'};
    if(name==='antigravity'){
      assert.match(prompt,/native file tools/);
      if(++attempts===1)throw Error('the "command" permission that headless mode cannot prompt for, so it was auto-denied.');
      assert.match(prompt,/partial changes/);
    }
    fs.writeFileSync(path.join(cwd,name),'code\n');
    return {text:'TEAM_OK'};
  }};
  const result=await team(root,'start a | b | c',opts);
  const id=result.split(' ')[0];
  assert.equal(attempts,2);
  const dir=path.join((await import('../src/trust.js')).storage(root,'teams'),id);
  const state=JSON.parse(fs.readFileSync(path.join(dir,'state.json')));
  assert.ok(Object.values(state.workers).every(w=>w.started<=w.ended));
  fs.writeFileSync(path.join(dir,'merged','codex'),'changed after review\n');
  await assert.rejects(team(root,'apply '+id,opts),/다시 검토/);
  assert.equal(git(root,'status','--porcelain'),'');
  await team(root,'review '+id,opts);
  await team(root,'apply '+id,opts);
  assert.equal(fs.readFileSync(path.join(root,'codex'),'utf8').trim(),'changed after review');
});

test('2.0.12 retry only failed worker and apply only approved file',async()=>{
  const root=repo(),counts={};
  const opts={confirm:async()=>true,run:async(name,{cwd,access})=>{
    if(access==='read')return {text:'TEAM_APPROVED'};
    counts[name]=(counts[name]||0)+1;
    if(name==='claude'&&counts[name]===1)throw Error('test interruption');
    fs.writeFileSync(path.join(cwd,name),'ok\n');
    return {text:'TEAM_OK',usage:{input_tokens:11,output_tokens:2}};
  }};
  await assert.rejects(team(root,'start a | b | c',opts),/interruption/);
  const id=(await team(root)).split(' ')[0];
  await assert.rejects(team(root,'retry '+id+' codex',opts),/실패한모델/);
  await team(root,'retry '+id+' claude',opts);
  assert.deepEqual(counts,{claude:2,codex:1,antigravity:1});
  await team(root,'finish '+id,opts);
  await team(root,'review '+id,opts);
  const command='apply '+id+' --pick';
  await assert.rejects(team(root,command,{...opts,chooseFiles:()=>'+forged'}),/불일치/);
  await team(root,command,{...opts,chooseFiles:patch=>patch.split(/(?=^diff --git )/m).find(p=>p.startsWith('diff --git a/codex '))});
  assert.equal(git(root,'status','--porcelain'),'?? codex');
});

test('15 rejected review gets a bounded approved repair, re-review and apply',async()=>{
 const root=repo();let reviews=0,repairs=0;
 const options={repair:true,confirm:async()=>true,run:async(name,{cwd,access})=>{
   if(access==='read')return {text:++reviews===1?'fix task\nTEAM_REJECTED':'TEAM_APPROVED'};
   if(path.basename(cwd)==='merged'){repairs++;fs.writeFileSync(path.join(cwd,'claude'),'fixed\n');}
   else fs.writeFileSync(path.join(cwd,name),'test\n');
   return {text:'TEAM_OK'};
 }};
 const id=(await team(root,'start a | b | c',options)).split(' ')[0];
 await team(root,'apply '+id,options);
 assert.equal(fs.readFileSync(path.join(root,'claude'),'utf8').trim(),'fixed');
 assert.deepEqual([reviews,repairs],[2,1]);
});
test('15 only approved hunks reach disk',async()=>{
 const root=repo();
 const lines=Array.from({length:40},(_,i)=>'line '+i);
 fs.writeFileSync(path.join(root,'sample.txt'),lines.join('\n')+'\n');
 git(root,'add','sample.txt');git(root,'-c','user.name=test','-c','user.email=test@example.org','commit','-m','sample');
 const options={confirm:async()=>true,run:async(name,{cwd,access})=>{
   if(access==='read')return {text:'TEAM_APPROVED'};
   if(name==='claude'){
     lines[0]='first';lines[35]='second';
     fs.writeFileSync(path.join(cwd,'sample.txt'),lines.join('\n')+'\n');
   }else fs.writeFileSync(path.join(cwd,name),'test\n');
   return {text:'TEAM_OK'};
 }};
 const id=(await team(root,'start a | b | c',options)).split(' ')[0];
 const {splitHunks}=await import('../src/hunks.js');
 await team(root,'apply '+id+' --pick',{...options,chooseFiles:diff=>{
   const h=splitHunks(diff.split(/(?=^diff --git )/m).find(x=>x.startsWith('diff --git a/sample.txt ')));
   return h.header+h.chunks[1];
 }});
 const output=fs.readFileSync(path.join(root,'sample.txt'),'utf8');
 assert.match(output,/second/);assert.doesNotMatch(output,/first/);
});
