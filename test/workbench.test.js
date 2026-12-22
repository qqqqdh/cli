import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import {Agent} from '../src/agent.js';
import {Activity,bindKey,messagesFor,turnFiles,lineRequest} from '../src/workbench.js';
import {fullDiff} from '../src/reviewPanel.js';

test('real tool state and safe shortcuts',()=>{
  const a=new Activity();a.reset();a.event('read_file','a','start');a.event('read_file','a','done');
  a.event('write_file','b','start');a.event('write_file','b','error');
  assert.match(a.summary(),/완료 1 \/ 2 · 실패 1/);
  assert.deepEqual(bindKey({f3:'logs'},'F3 off'),{});
  assert.throws(()=>bindKey({},'F2 shell'));
});
test('search separates tools and jumps to matching line',()=>{
  const m=[{role:'tool',content:'hello'},{role:'assistant',content:'a\nhello'}];
  assert.equal(messagesFor(m,'HELLO')[0].line,1);
  assert.equal(messagesFor(m,'',true).length,1);
});
test('diff row to draft and guarded restore',async t=>{
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'workbench-'));
  t.after(()=>fs.rmSync(cwd,{recursive:true,force:true}));
  const p=path.join(cwd,'a'),turn=[{path:p,before:'first',after:'mid'},{path:p,before:'mid',after:'last'}];
  const files=turnFiles(turn,cwd);
  const e={out:{isTTY:true,ollacodeScreen:true},cols:80,bodyRows:20,clearRegion(){},draw(){}};
  const result=fullDiff(e,files,'test',true);
  e.handler('',{name:'down'});e.handler('',{name:'r'});
  assert.match(lineRequest(files[0],(await result).row),/변경 후 1행.*last/);
  const a={cwd,undoStack:[turn,[...turn]],addContext(){}};
  const undo=()=>Agent.prototype.undoFile.call(a,turn,p);
  assert.throws(undo,/최근/);a.undoStack.pop();
  fs.writeFileSync(p,'outside');assert.throws(undo,/외부/);
  fs.writeFileSync(p,'last');undo();assert.equal(fs.readFileSync(p,'utf8'),'first');assert.equal(turn.length,0);
});
