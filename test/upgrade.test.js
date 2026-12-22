import test from 'node:test';
import assert from 'node:assert/strict';
import os from 'node:os';
import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
const dir=fs.mkdtempSync(path.join(os.tmpdir(),'olla17-'));
process.env.HOME=process.env.USERPROFILE=dir;
test.after(()=>fs.rmSync(dir,{force:true,recursive:true,maxRetries:5}));
const {seal,unseal}=await import('../src/vault.js');
const {archived,saveSession,newSession,listSessions,SESSIONS_DIR}=await import('../src/sessions.js');
const {openBuffer}=await import('../src/codeEditor.js');
const {SkillRegistry}=await import('../src/skills.js');
const {prepare,dock}=await import('../src/consoleFlow.js');
const {containerCommand}=await import('../src/runtime.js');
test('scope binding, fresh IV, authenticated ciphertext and cold process read',()=>{
 const x=seal('민감한 기록','test');
 assert.notEqual(x,seal('민감한 기록','test'));
 assert.throws(()=>unseal(x,'other'));
 assert.throws(()=>unseal(x.slice(0,30)+'AAAA'+x.slice(34),'test'));
 assert.equal(execFileSync(process.execPath,['--input-type=module','-e',"import {unseal} from './src/vault.js';process.stdout.write(unseal(process.argv[1],'test'))",x],{encoding:'utf8',windowsHide:true}),'민감한 기록');
});
test('legacy sessions migrate on save, archive restores encrypted transcript',()=>{
 const s=newSession(dir,'test');s.messages=[{role:'user',content:'first'}];
 fs.mkdirSync(SESSIONS_DIR,{recursive:true});
 const f=path.join(SESSIONS_DIR,s.id+'.json');
 fs.writeFileSync(f,JSON.stringify(s));
 assert.equal(listSessions(dir)[0].messages[0].content,'first');
 s.messages.unshift({role:'system',content:'system'});
 saveSession(s);
 assert.ok(fs.readFileSync(f+'.previous','utf8').startsWith('olla1.'));
 for(let i=0;i<32;i++)saveSession({...newSession(dir,'test'),messages:s.messages});
 assert.equal(listSessions(dir,100).length,30);
 assert.equal(archived(dir).length,3);
 assert.equal(archived(dir)[0].messages[0].content,'first');
});
test('large UTF8 edit and size guard',()=>{
 const f=path.join(dir,'sample');fs.writeFileSync(f,'가나다\n'.repeat(250000));
 const b=openBuffer(dir,'sample');b.save(b.text+'끝');
 assert.ok(fs.readFileSync(f,'utf8').endsWith('끝'));
 assert.throws(()=>b.save('a'.repeat(8388609)),/8 MiB/);
});
test('create and render skill without substitution or overwrite',()=>{
 const s=new SkillRegistry({cwd:dir});
 s.create('demo-review');
 assert.match(s.render(s.get('demo-review'),"a$&b"),/a\$&b/);
 assert.throws(()=>s.create('demo-review'));
 assert.throws(()=>s.create('../other'));
});
test('team preflight keeps untracked files and reports paths',async()=>{
 const root=path.join(dir,'git');fs.mkdirSync(root);
 const git=(...args)=>execFileSync('git',args,{cwd:root,windowsHide:true});
 git('init','-q');git('-c','user.name=Tester','-c','user.email=test@example.invalid','commit','--allow-empty','-qm','init');
 await prepare(root,{});
 fs.writeFileSync(path.join(root,'work'),'ok');
 let lines;await assert.rejects(prepare(root,{viewLines:(title,data)=>lines=data}),/작업 폴더/);
 assert.match(lines.join(''),/work/);assert.equal(git('status','--porcelain').toString().trim(),'?? work');
});
test('mode-aware shortcuts and network policy',()=>{
 assert.match(dock(dir,{},110,'편집')[0],/rewind/);
 assert.doesNotMatch(dock(dir,{},110,'일반')[0],/changes/);
 process.env.OLLACODE_DOCKER_NETWORK='none';
 assert.ok(containerCommand('codex','read',dir).includes('--network=none'));
 process.env.OLLACODE_DOCKER_NETWORK='invalid';
 assert.throws(()=>containerCommand('claude'));
});
