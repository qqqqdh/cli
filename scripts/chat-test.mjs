import os from 'node:os';
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
const root=path.resolve(process.argv[2]||'.');
const home=fs.mkdtempSync(path.join(os.tmpdir(),'ui19-'));
process.env.USERPROFILE=process.env.HOME=home;
process.env.TERM='xterm-256color';
const inline=process.argv.includes('--inline');
const escape=process.argv.includes('--escape');
if(inline)process.env.OLLACODE_INLINE='1';
else delete process.env.OLLACODE_INLINE;
process.chdir(home);
fs.mkdirSync('.ollacode');
fs.writeFileSync('.ollacode/history','legacy');
fs.writeFileSync('.ollacode/config.json',JSON.stringify({warmup:false,model:'deepseek-r1:8b',ollamaHost:'http://127.0.0.1:1'}));
for(const name of ['index.html','style.css','app.js','secret.js'])fs.writeFileSync(name,'demo'+name);
for(const stream of [process.stdin,process.stdout])Object.defineProperty(stream,'isTTY',{value:true});
Object.defineProperty(process.stdout,'columns',{value:92});
Object.defineProperty(process.stdout,'rows',{value:24});
const load=f=>import(pathToFileURL(path.join(root,'src',f+'.js')));
const {Editor}=await load('editor'),{Agent}=await load('agent'),{main}=await load('index');
const write=process.stdout.write.bind(process.stdout);
let buf='',e,n=0,reads=0;
process.stdout.write=s=>{buf+=s;return true};
const orig=Editor.prototype.readLine;
Editor.prototype.readLine=function(o){
 e=this;const wait=orig.call(e,o);
 if(!reads++){e.dispatch('어떤식으로 개편하면 좋을까?',{name:'paste'});e.dispatch('',{name:'return'});}
 else {
   e.dispatch('초안 유지',{name:'paste'});
   e.dispatch('',{name:'pageup'});
   assert.match(buf.slice(-1500),/대화 기록/);
   const start=buf.length;
   e.dispatch('',{name:'home'});
   assert.match(buf.slice(start),/어떤식으로 개편/);
   e.dispatch('',{name:'escape'});
   assert.match(buf.slice(-500),/초안 유지/);
   e.dispatch('',{name:'u',ctrl:true});
   e.dispatch('',{name:'d',ctrl:true});
 }
 return wait;
};
const observed=[];
Agent.prototype.chat=async function* (req){
 observed.push(req);
 if(++n===1){
   yield {message:{thinking:'HIDDEN'}};
   for(let i=0;i<60;i++)yield {message:{content:'출력 줄 '+i+'\n'}};
   e.dispatch('다음 요청',{name:'paste'});e.dispatch('',{name:'return'});
 }else if(n===2){
   if(escape)e.dispatch('',{name:'escape'});
   else {e.dispatch('즉시 요청',{name:'paste'});e.dispatch('',{name:'tab'});}
   req.signal.throwIfAborted();
 }
 yield {done:true,message:{content:'완료'}};
};
process.exit=code=>assert.equal(code,0);await main(['--no-mcp']);
assert.equal(n,escape?2:3,buf.slice(-1000));
assert.equal(observed[0].think,false);
for(const f of ['index.html','style.css','app.js'])assert.ok(observed[0].messages.at(-1).content.includes(f));
assert.ok(!observed[0].messages.at(-1).content.includes('secret.js'));
if(escape)assert.match(buf,/\/retry 재시도/);
else assert.match(observed[2].messages.at(-1).content,/즉시 요청/);
assert.ok(!buf.includes('HIDDEN')&&!buf.includes('기록 저장 실패'));
assert.deepEqual(buf.match(/\x1b\[\?1049[hl]/g)??[],inline?[]:['\x1b[?1049h','\x1b[?1049l']);
if(!inline)assert.ok(buf.indexOf('?1049h')<buf.indexOf('Ollacode') && buf.indexOf('?1049l')>buf.lastIndexOf('초안 유지'));
if(!inline){
  assert.equal(buf.split('Ollacode').length-1,1);
  assert.match(buf,/Ollacode.*v2\.\d+\.\d+.*일반.*매번 확인/);
  assert.doesNotMatch(buf,/\bask\b|MCP   \d+ 스킬|\/start 시작 안내/);
  assert.ok(buf.includes('\x1b[4;24r'));
  assert.ok(buf.includes('\x1b[r\x1b[?1049l'));
  assert.ok(buf.includes('\x1bD\x1bD\x1bD\x1b[3A'));
}else assert.ok(!buf.includes('\x1b[4;24r'));
assert.equal(buf.split('⎿ 중단됨').length-1,1);
assert.ok(buf.includes('대기 1')&&buf.includes('Enter 다음 요청'));
assert.equal(fs.readFileSync('.ollacode/history','utf8'),'legacy');
const dir='.ollacode/input-history-v2';
assert.ok(fs.readFileSync(path.join(dir,fs.readdirSync(dir)[0]),'utf8').startsWith('olla1.'));
write('PASS 60 lines, '+(inline?'inline':'dedicated')+' screen, transcript, draft, queue, interrupt, web context, hidden thoughts, encrypted history beside legacy file\n');

