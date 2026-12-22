import test from 'node:test';
import assert from 'node:assert/strict';
import {PassThrough} from 'node:stream';
import {Editor} from '../src/editor.js';
import {watchChat} from '../src/chatDock.js';
import {MarkdownStream} from '../src/markdown.js';

function fixture(t){
  const input=new PassThrough(),out=new PassThrough();
  Object.assign(out,{isTTY:true,ollacodeScreen:true,columns:75,rows:20,statusRows:3});
  const editor=new Editor({input,output:out});
  t.after(()=>{editor.restore();input.destroy();});
  return {editor,out,input};
}
const up='\x1b[<64;1;4M',down='\x1b[<65;1;4M';
const prompt={prompt:()=>'❯ ',history:['old input'],onTranscript:()=>assert.fail('unexpected pager'),footer:()=>['footer']};

test('multiline shell detail has one physical row per entry, mouse cannot approve',async t=>{
  const {editor,input}=fixture(t);
  const answer=editor.select('run_shell 실행할까요?',Array.from('yand',label=>({label})),
    {shortcuts:'yand',detail:["@'\r\nconst fs=require('fs');\nconsole.log(1);\r\n'@ | node"]});
  for(let i=0;i<5;i++){editor.redraw();assert.equal(editor.rowsAbove,9);}
  input.write(up+down+'\x1b[<0;1;4M\x1b[<0;1;4m');
  input.write('n');
  assert.equal(await answer,2);
  assert.equal(editor.rowsAbove,0);
});

test('wheel scrolls content but keyboard arrows navigate history',async t=>{
  const {editor,out,input}=fixture(t);
  out.scrollback.append('한국어\n'.repeat(100));
  const line=editor.readLine(prompt);
  input.write('draft');
  input.write(up.slice(0,4));input.write(up.slice(4)+up);
  assert.equal(out.scrollback.offset,6);
  input.write(down.repeat(2));assert.equal(out.scrollback.offset,0);
  input.write('\r');assert.equal(await line,'draft');
  const previous=editor.readLine(prompt);
  input.write('\x1b[A');input.write('\r');assert.equal(await previous,'old input');
});

test('new output holds the reading position through stream completion and preserves draft cursor',async t=>{
  const {editor,out,input}=fixture(t);
  const pending=[];
  const stop=watchChat(editor,{provider:'ollama',model:'test'},'test','일반',pending,()=>assert.fail());
  const md=new MarkdownStream({out});
  md.push('first\n'.repeat(80));
  input.write('abc');input.write('\x1b[D');input.write(up);
  md.push('last\n');md.end();stop();
  assert.equal(out.scrollback.offset,4);
  const line=editor.readLine(prompt);
  input.write('\x1b[F');
  assert.equal(out.scrollback.offset,0);
  input.write('X');input.write('\r');assert.equal(await line,'abXc');
  assert.deepEqual(pending,[]);
});

test('mouse tracking is disabled on restore and absent outside dedicated screen',t=>{
  const {editor,out}=fixture(t);
  assert.match(out.read().toString(),/\?1006h/);
  editor.restore();
  assert.match(out.read().toString(),/\?1006l/);
  const input=new PassThrough(),output=new PassThrough();
  const plain=new Editor({input,output});plain.restore();input.destroy();
  assert.doesNotMatch(output.read().toString(),/\?100[06]/);
});
