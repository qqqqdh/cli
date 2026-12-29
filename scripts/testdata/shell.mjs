import fs from 'node:fs';

import path from 'node:path';
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {createRequire} from 'node:module';
const root=path.resolve(process.argv[2]??'.');
const require=createRequire(path.resolve(process.argv[3]??'.qa/ui-check','package.json'));
const {Terminal}=require('@xterm/headless');
const home=process.cwd();
let before,after,early,exitCode=0;
process.env.USERPROFILE=process.env.HOME=home;
process.env.TERM='xterm-256color';
delete process.env.OLLACODE_INLINE;
process.chdir(home);
fs.mkdirSync('.ollacode');
fs.writeFileSync('.ollacode/config.json',JSON.stringify({warmup:false,permissionMode:'ask',ollamaHost:'http://127.0.0.1:1'}));
for(const s of [process.stdin,process.stdout])Object.defineProperty(s,'isTTY',{value:true});
Object.defineProperties(process.stdout,{columns:{value:100},rows:{value:26}});
const load=name=>import(pathToFileURL(path.join(root,'src',name+'.js')));
const {Editor}=await load('editor'),{Agent}=await load('agent'),{main}=await load('index');
const t=new Terminal({cols:100,rows:26,allowProposedApi:true,convertEol:true});
const write=process.stdout.write.bind(process.stdout);
let buf='',calls=0,turns=0,inputs=0;
process.stdout.write=s=>{buf+=String(s);return true;};
async function screen(){
  const text=buf;buf='';
  await new Promise(r=>t.write(text,r));
  return Array.from({length:26},(_,i)=>t.buffer.active.getLine(i).translateToString(true)).join('\n');
}
const command=["@'","const fs=require('fs'),path=require('path'),{spawn}=require('child_process');",
  "fs.appendFileSync(path.join(process.cwd(),'executions.txt'),'1');","'@ | node"].join('\r\n');
Agent.prototype.chat=async function*(){
  if(turns++===0)yield {done:true,message:{tool_calls:[{function:{name:'run_shell',arguments:{command}}}]}};
  else yield {done:true,message:{content:'검증 완료'}};
};
const select=Editor.prototype.select,read=Editor.prototype.readLine;
Editor.prototype.select=async function(title,...args){
  assert.match(title,/run_shell/);
  calls++;
  const answer=select.call(this,title,...args);
  for(let i=0;i<4;i++)this.redraw();
  process.stdin.emit('data',Buffer.from('\x1b[<65;1;4M'));
  const page=await screen();
  before=page;early=fs.existsSync('executions.txt');
  this.dispatch('y',{name:'y'});
  return answer;
};
Editor.prototype.readLine=async function(options){
  const result=read.call(this,options);
  if(!inputs++){
    this.dispatch('로컬 승인 검증',{name:'paste'});this.dispatch('',{name:'return'});
  }else{
    const page=await screen();
    after=page;
    this.dispatch('',{name:'d',ctrl:true});
  }
  return result;
};
process.exit=code=>{exitCode=code};
await main(['--no-mcp']);
write(JSON.stringify({calls,before,after,early,exitCode}));
process.stdin.pause();t.dispose();
