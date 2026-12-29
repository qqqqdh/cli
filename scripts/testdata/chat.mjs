import fs from 'node:fs';
import path from 'node:path';

import {pathToFileURL} from 'node:url';
const root=path.resolve(process.argv[2]||'.');
const home=process.cwd();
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
let transcript,top,draft,exitCode=0;
let buf='',e,n=0,reads=0;
process.stdout.write=s=>{buf+=s;return true};
const orig=Editor.prototype.readLine;
Editor.prototype.readLine=function(o){
 e=this;const wait=orig.call(e,o);
 if(!reads++){e.dispatch('어떤식으로 개편하면 좋을까?',{name:'paste'});e.dispatch('',{name:'return'});}
 else {
   e.dispatch('초안 유지',{name:'paste'});
   e.dispatch('',{name:'pageup'});
   transcript=buf.slice(-1500);
   const start=buf.length;
   e.dispatch('',{name:'home'});
   top=buf.slice(start);
   e.dispatch('',{name:'escape'});
   draft=buf.slice(-500);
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
process.exit=code=>{exitCode=code};await main(['--no-mcp']);
write(JSON.stringify({exitCode,n,transcript,top,draft,buf,think:observed[0].think,first:observed[0].messages.at(-1).content,third:observed[2]?.messages.at(-1).content}));
