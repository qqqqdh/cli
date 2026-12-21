import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { PassThrough, Writable } from 'node:stream';
import { welcome, messageFor } from '../src/terminal.js';
import { strWidth } from '../src/ui.js';
import { Agent } from '../src/agent.js';
import { Editor } from '../src/editor.js';
import { DEFAULT_CONFIG } from '../src/config.js';

test('welcome fits narrow terminals and sanitizes paths',()=>{
  for (const width of [20,36,55,80,104]) {
    const text=welcome({width,cwd:'project/'+('한글 파일 이름'.repeat(18))+'\nend',version:'0.5.0',
      git:{branch:'feature/'+'x'.repeat(150),changed:2},model:'codex',servers:2,skills:90});
    for (const line of text.split('\n')) assert.ok(strWidth(line)<width,line);
    assert.match(text,/Ollacode/);
  }
  assert.match(messageFor(Error('401 Unauthorized'),'antigravity'),/agy login/);
});

function setup(t) {
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'olla-check-'));
  t.after(()=>fs.rmSync(cwd,{recursive:true,force:true}));
  return new Agent({cwd,config:{...DEFAULT_CONFIG,permissionMode:'auto',maxTurns:2},
    skills:{list:()=>[],suggest:()=>[]},mcp:{directTools:()=>[],relevantTo:()=>[]}});
}

test('plan denies edits even with automatic permissions and restores normal tools',async t=>{
  const agent=setup(t);
  agent.planning=true;
  const tools=agent.buildTools().handlers;
  assert.deepEqual([...tools.keys()].sort(),['glob','grep','list_dir','read_file']);
  const call = {function:{name:'write_file',arguments:{path:'fake',content:'oops'}}};
  let n=0;
  agent.chat=async function*(){yield {done:true,message:n++ ? {content:'end'} : {tool_calls:[call]}};};
  await agent.run('plan',new AbortController().signal);
  assert.equal(fs.existsSync(path.join(agent.cwd,'fake')),false);
  agent.planning=false;
  agent.invalidate();
  assert.ok(agent.buildTools().handlers.has('edit_file'));
});

test('undo checks every changed file first and preserves intervening edits',async t=>{
  const agent=setup(t);
  const file=path.join(agent.cwd,'file');
  const second=path.join(agent.cwd,'created');
  fs.writeFileSync(file,'before');
  agent.undoStack.push([]);
  for (const [p,content] of [[file,'one'],[file,'two'],[second,'new']]) {
    const r=await agent.executeTool('write_file',{path:p,content},agent.buildTools().handlers,new AbortController().signal);
    assert.ok(!r.isError);
  }
  fs.writeFileSync(file,'mine');
  assert.throws(()=>agent.undo(),/외부/);
  assert.equal(fs.readFileSync(second,'utf8'),'new');
  assert.equal(fs.readFileSync(file,'utf8'),'mine');
  fs.writeFileSync(file,'two');
  agent.undo();
  assert.equal(fs.readFileSync(file,'utf8'),'before');
  assert.ok(!fs.existsSync(second));
});

test('argument commands wait for input and large menus scroll',async t=>{
  const input=new PassThrough();
  let screen='';
  const output=new Writable({write(b,e,done){screen=b.toString();done();}});
  output.rows=8; output.columns=48;
  const editor=new Editor({input,output});
  t.after(()=>{editor.restore();input.destroy();});
  const read=editor.readLine({history:[],prompt:()=>'> ',complete:({before})=>before==='/plan'?
    {items:[{label:'/plan',value:'/plan ',needsArg:true}],replace:5}:null});
  input.write('/plan'); input.write('\r'); input.write('한글'); input.write('\r');
  assert.equal(await read,'/plan 한글');
  const choice=editor.select('select',Array.from({length:40},(_,i)=>({label:'item'+i,hint:'abc'.repeat(80)})));
  editor.handler('',{name:'end'});
  assert.match(screen,/item39/);
  assert.ok(screen.split('\n').length<=8);
  editor.handler('',{name:'return'});
  assert.equal(await choice,39);
});

test('Duo detects rapid equal-size writes and skips identical content',async t=>{
  const {workspaceSnapshot,changedFiles}=await import('../src/duoWorkspace.js');
  const {cwd}=setup(t);
  const file=path.join(cwd,'fast.txt');
  fs.writeFileSync(file,'v1');
  const before=await workspaceSnapshot(cwd);
  fs.writeFileSync(file,'v2');
  const after=await workspaceSnapshot(cwd,before);
  assert.deepEqual(changedFiles(before,after),['fast.txt']);
  assert.deepEqual(changedFiles(after,await workspaceSnapshot(cwd,after)),[]);
});
