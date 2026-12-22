import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { PassThrough, Writable } from 'node:stream';
import { welcome, messageFor, modelBar, clearViewport, pinStatus } from '../src/terminal.js';
import { strWidth } from '../src/ui.js';
import { Agent } from '../src/agent.js';
import { Editor } from '../src/editor.js';
import { DEFAULT_CONFIG } from '../src/config.js';

test('pinned status reserves rows, refreshes model and resets scroll margins',()=>{
  let buf='';
  const out=new Writable({write(chunk,_,done){buf+=chunk;done();}});
  out.columns=90;out.rows=24;
  const config={provider:'codex',permissionMode:'ask',providerModels:{codex:'gpt-test'},providerEfforts:{codex:'medium'}};
  const stop=pinStatus(out,config,'test');
  assert.ok(buf.startsWith('\x1b[4;24r\x1b[1;1H'));
  assert.match(buf,/Ollacode · 일반.*test.*매번 확인.*Codex.*gpt-test.*medium/);
  assert.doesNotMatch(buf,/\bask\b/);
  buf='';
  out.refreshStatus('일반');
  assert.equal(buf,'');
  config.providerEfforts.codex='high';
  out.refreshStatus('설계');
  assert.match(buf,/설계.*high/);
  out.rows=8;out.emit('resize');
  assert.equal(out.statusRows,0);
  out.rows=32;out.emit('resize');
  assert.ok(buf.includes('\x1b[4;32r'));
  stop();
  assert.ok(buf.endsWith('\x1b[r'));
  assert.equal(out.listenerCount('resize'),0);
});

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

test('clear only the interactive viewport and redraw current model without stale selections',async()=>{
  let rendered='';
  const out=new Writable({write(chunk,_,done){rendered+=chunk.toString();done();}});
  out.columns=78;out.rows=22;
  clearViewport(out);
  assert.equal(rendered,'');
  out.isTTY=true;
  clearViewport(out);
  if(process.env.TERM!=='dumb')assert.equal(rendered,'\x1b[2J\x1b[H');
  const config={provider:'ollama',model:'local:1',providerModels:{codex:'gpt-test'},providerEfforts:{codex:'high'}};
  const input=new PassThrough();
  const editor=new Editor({input,output:out});
  try{
    const read=()=>editor.readLine({header:w=>modelBar(config,w),prompt:()=>'❯ ',history:[],transient:v=>v==='/model'});
    const first=read();
    assert.match(rendered,/local:1/);
    for(const c of '/model')editor.dispatch(c,{name:c});
    editor.dispatch('',{name:'return'});
    assert.equal(await first,'/model');
    assert.ok(!editor.drawn);
    config.provider='codex';
    rendered='';
    const next=read();
    assert.match(rendered,/Codex.*gpt-test.*high/);
    assert.doesNotMatch(rendered,/local:1|\/model/);
    assert.equal(editor.rowsAbove,1);
    editor.dispatch('',{ctrl:true,name:'d'});
    await next;
    for(const w of [19,36,64,80])for(const line of modelBar(config,w))assert.ok(strWidth(line)<=w);
  }finally{editor.restore();input.end();}
});

test('2.0.13 interactive auto edit summarizes a minified stylesheet and preserves all bytes',async t=>{
 const agent=setup(t);
 agent.interactiveStats=true;
 const content='*{box-sizing:border-box} '.repeat(240);
 const original=process.stdout.write;
 let output='';
 try{
   process.stdout.write=s=>{output+=s;return true;};
   const r=await agent.executeTool('write_file',{path:'style.css',content},agent.buildTools().handlers,new AbortController().signal);
   assert.ok(!r.isError,r.text);
 }finally{process.stdout.write=original;}
 assert.equal(fs.readFileSync(path.join(agent.cwd,'style.css'),'utf8'),content);
 assert.match(output,/style\.css.*\/changes/);
 assert.doesNotMatch(output,/box-sizing/);
});

test('16 last direct edit restores pre-turn conversation and file',async t=>{
 const agent=setup(t);
 agent.capabilities=['tools'];
 let n=0;
 agent.chat=async function*(){yield {done:true,message:n++?{content:'done'}:{tool_calls:[{function:{name:'write_file',arguments:{path:'draft.txt',content:'draft'}}}]}};};
 await agent.run('write draft',new AbortController().signal);
 const turn=agent.undoStack.at(-1);
 assert.equal(turn.dialog.messages.length,0);
 assert.equal(fs.readFileSync(path.join(agent.cwd,'draft.txt'),'utf8'),'draft');
 agent.undo();agent.restoreSession(turn.dialog);
 assert.equal(agent.messages.length,1);
 assert.ok(!fs.existsSync(path.join(agent.cwd,'draft.txt')));
});
