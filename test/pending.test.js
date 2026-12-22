import assert from 'node:assert/strict';
import test from 'node:test';
import {PassThrough} from 'node:stream';
import {Editor} from '../src/editor.js';
import {watchChat} from '../src/chatDock.js';
import {Pending} from '../src/pending.js';
import {Agent} from '../src/agent.js';
import {DEFAULT_CONFIG} from '../src/config.js';

test('20 pause, reorder, edit and discard without executing slash commands',()=>{
  const p=new Pending();p.items.push('A','B');p.stop('pause');
  assert.equal(p.take(),undefined);
  p.items.unshift('urgent');p.stop('priority');assert.equal(p.take(),'urgent');assert.equal(p.take(),undefined);
  p.change('first',1);p.change('edit',0,'한국어');
  assert.throws(()=>p.change('edit',0,' !exit'));
  p.change('resume');assert.equal(p.take(),'한국어');p.change('remove',0);
  p.items.push('A','B');p.stop('all');assert.equal(p.items.length,0);
});
test('20 Korean UTF8 fragments, resize, multiline paste and interrupt controls',async t=>{
  const input=new PassThrough(),out=Object.assign(new PassThrough(),{isTTY:true,ollacodeScreen:true,columns:60,rows:8});
  const e=new Editor({input,output:out}),p=new Pending();
  t.after(()=>{e.restore();input.destroy();});
  const stop=watchChat(e,{model:'test'},'.','일반',p.items,r=>p.stop(r),p);
  input.write('invisible');input.write('\r');assert.deepEqual(p.items,[]);
  out.rows=30;out.emit('resize');
  for(const byte of Buffer.from('한글'))input.write(Buffer.from([byte]));
  input.write('\r');assert.deepEqual(p.items,['한글']);
  input.write('\x10');assert.equal(p.paused,true);
  input.write('\x18');assert.deepEqual(p.items,[]);
  input.write('\x1b[200~문서\r\n수정\x1b[201~');input.write('\x1b[D');
  stop();
  const line=e.readLine({prompt:()=>'> ',history:[]});input.write('가');input.write('\r');
  assert.equal(await line,'문서\n수가정');
});
test('20 reconnect once on pre-response disconnect, never after a partial',async()=>{
  for(const partial of [false,true]){
    const a=new Agent({cwd:process.cwd(),config:{...DEFAULT_CONFIG,maxTurns:2},skills:{list:()=>[]},mcp:{servers:new Map()}});
    a.interactiveStats=true;a.liveUpdates=()=>null;a.snapshot={tools:{defs:[],handlers:new Map()}};
    a.buildUserMessage=async content=>({role:'user',content});a.prepareContext=async()=>a.messages;
    let calls=0;
    a.chat=async function*(){if(++calls===1){if(partial)yield {message:{content:'half'}};throw Error('ECONNRESET');}yield {message:{content:'ok'},done:true};};
    const result=a.run('test',new AbortController().signal);
    if(partial)await assert.rejects(result,/ECONNRESET/);else await result;
    assert.equal(calls,partial?1:2);
  }
});
