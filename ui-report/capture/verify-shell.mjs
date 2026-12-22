// Exercise the Windows approval UI with a fixed, local command in an isolated sample.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
import {createRequire} from 'node:module';
const root=path.resolve(process.argv[2]??'.');
const require=createRequire(path.resolve(process.argv[3]??'.qa/ui-check','package.json'));
const {Terminal}=require('@xterm/headless');
const home=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-shell-ui-'));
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
  assert.equal(page.match(/run_shell 실행할까요/g)?.length,1);
  assert.match(page,/같은 명령만/);
  assert.ok(!fs.existsSync('executions.txt'));
  this.dispatch('y',{name:'y'});
  return answer;
};
Editor.prototype.readLine=async function(options){
  const result=read.call(this,options);
  if(!inputs++){
    this.dispatch('로컬 승인 검증',{name:'paste'});this.dispatch('',{name:'return'});
  }else{
    const page=await screen();
    assert.doesNotMatch(page,/run_shell 실행할까요/);
    assert.match(page,/완료\s+run_shell/);
    this.dispatch('',{name:'d',ctrl:true});
  }
  return result;
};
process.exit=code=>assert.equal(code,0);
await main(['--no-mcp']);
assert.equal(calls,1);assert.equal(fs.readFileSync('executions.txt','utf8'),'1');
write('PASS Windows run_shell: 1 approval, 4 redraws, 1 execution, 0 stale prompts\n');
process.stdin.pause();t.dispose();
