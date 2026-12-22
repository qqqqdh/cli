import test from 'node:test';
import assert from 'node:assert/strict';
import {rank} from '../src/repl.js';
import {chooseModel} from '../src/modelCatalog.js';
import {teamBar,statusRow} from '../src/terminal.js';
import {strWidth} from '../src/ui.js';

test('2.0.11 /model prioritizes commands without hiding explicit skill names',()=>{
 const list=[{name:'model-merging',skill:true},{name:'models'},{name:'model'}];
 assert.deepEqual(rank(list,'model').map(i=>i.name),['model','models']);
 assert.equal(rank(list,'model-m')[0].name,'model-merging');
});
test('2.0.11 /effort uses supported levels and actual variant IDs',async()=>{
 const load=async()=>[{model:'a-high',efforts:['high','low'],variants:{low:'a-low',high:'a-high'}}];
 assert.deepEqual(await chooseModel({},'antigravity','a-high','high',load,'low'),{model:'a-low',effort:'low'});
 await assert.rejects(chooseModel({},'antigravity','a-high','high',load,'ultra'),/지원 단계/);
});
test('2.0.11 responsive status drops whole hints before clipping',()=>{
 for(const n of [36,52,79,120]){
  const line=statusRow('매번 확인',['ctx 14%','준비 중 333초','이미지 가능','/ 명령  @ 파일  ? 도움말'],n);
  assert.ok(strWidth(line)<=n);assert.doesNotMatch(line,/…/);
  assert.equal(teamBar({provider:'codex'},n).length,3);
 }
});

import {splitPatch,pickPatch,progressRows,logRow} from '../src/reviewPanel.js';
import {FileIndex} from '../src/files.js';
test('2.0.12 compact rows contain 5453-character CSS and Korean wide text',()=>{
 for(const w of [28,40,80,156])for(const content of ['a'.repeat(5453),'테스트😀\n'.repeat(500)]){
  const row=logRow('완료',content,'',w);
  assert.ok(strWidth(row)<w);assert.doesNotMatch(row,/[\r\n]/);
 }
});
test('2.0.12 whole patch selection preserves bytes and ignores fake git headers in code',async()=>{
 const a='diff --git a/a b/a\n+diff --git not a file\n',b='diff --git a/b b/b\n+ok\n';
 const keys=[2,1,0];
 assert.deepEqual(splitPatch(a+b),[a,b]);
 assert.equal(await pickPatch({select:()=>keys.shift(),viewLines:async()=>{}},a+b),b);
 assert.equal(await pickPatch({select:()=>-1},a+b),null);
});
test('2.0.12 exact path matches outrank prefixes and elapsed time freezes',()=>{
 const f=new FileIndex('.');
 f.files=['short/testsuite','deep/dir/tests','other/deep/dir/tests'];f.at=Date.now();
 assert.equal(f.match('deep\\dir\\tests')[0],'deep/dir/tests');
 const row=progressRows({workers:{codex:{started:1,ended:3123,tokens:700}}},90000)[0];
 assert.match(row,/3초.*700 토큰/);
});
import {containerCommand,missingFlags} from '../src/runtime.js';
import {recoveryState} from '../src/service.js';
import {recentUsage} from '../src/usage.js';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

test('2.0.13 docker separates model, read and edit access',()=>{
 const model=containerCommand('codex'),read=containerCommand('claude','read','.'),edit=containerCommand('antigravity','edit','.');
 assert.equal(model[0],'docker');
 assert.ok(model.includes('--cap-drop=ALL'));
 assert.ok(!model.some(x=>x.includes('type=bind')));
 assert.ok(read.some(x=>x.endsWith('target=/work,readonly')));
 assert.ok(edit.some(x=>x.endsWith('target=/work')));
 assert.throws(()=>containerCommand('other'));
 assert.deepEqual(missingFlags('claude','--tools --input-format --output-format --model --effort-extra'),['--effort']);
});
test('2.0.13 never repeat dispatched, cancelled or recovered jobs',()=>{
 assert.equal(recoveryState({},null,false).recovered,true);
 assert.equal(recoveryState({recovered:true},null,false).state,'실패');
 assert.equal(recoveryState({team:'one'},'작업 중',false).state,'실패');
 assert.equal(recoveryState({team:'one'},'적용 대기',false).state,'검토 완료');
 assert.equal(recoveryState({team:'one'},'적용 대기',true).state,'취소');
});
test('2.0.13 recent usage reads whole UTF8 lines across blocks',t=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'olla-log-'));
 t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
 const f=path.join(dir,'history'),tail='테스트'.repeat(9000)+'\n끝\n';
 fs.writeFileSync(f,'a\n'.repeat(100000)+tail);
 const part=recentUsage(f,2);
 assert.ok(part.endsWith(tail)&&part.length<100000);
});
