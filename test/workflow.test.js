import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { editFile, openBuffer } from '../src/codeEditor.js';
import { gitDiff, trio } from '../src/workflow.js';

const temp = t => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(),'olla-test-'));
  t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
  return dir;
};
test('editor handles Korean, undo, CRLF, save and conflict', async t=>{
  const dir=temp(t), file=path.join(dir,'한 글.js');
  fs.writeFileSync(file,'abc\r\ndef');
  const doc=openBuffer(dir,'한 글.js');
  const editor={cols:70,out:{rows:16},draw(){},clearRegion(){}};
  const finished=editFile(editor,dir,'한 글.js');
  const key=(name,s,ctrl=false)=>editor.handler(s,{name,ctrl});
  key('end'); key('paste','한글\n추가'); key('backspace'); key('z',null,true); key('s',null,true); key('escape');
  await finished;
  assert.equal(fs.readFileSync(file,'utf8'),'abc한글\r\n추가\r\ndef');
  assert.throws(()=>doc.save('oops'),/외부/);
  assert.throws(()=>openBuffer(dir,'../outside.txt'));
});
test('Git separates index and worktree', async t=>{
  const dir=temp(t), file=path.join(dir,'a b.js');
  const git=(...args)=>execFileSync('git',args,{cwd:dir});
  git('init','-q'); fs.writeFileSync(file,'first\n'); git('add','a b.js');
  fs.writeFileSync(file,'second\n');
  assert.match(await gitDiff(dir,'a b.js'),/\+second/);
  assert.match(await gitDiff(dir,'--staged a b.js'),/\+first/);
});
test('trio starts all readers before waiting and blocks incomplete handoff',async()=>{
  const started=[];
  const run=async(p,options)=>{
    started.push(p);
    await Promise.resolve();
    assert.equal(started.length,3);
    assert.equal(options.access,'read');
    return {text:'done'};
  };
  const args=['.','goal',new AbortController().signal,()=>{},{ }];
  assert.match(await trio(...args,run),/antigravity/);
  await assert.rejects(trio(...args,async p=>{ if(p==='claude') throw Error(); return {text:'ok'}; }),/미완료/);
});
