import fs from 'node:fs';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {randomUUID} from 'node:crypto';
import {stripVTControlCharacters as clean} from 'node:util';
import {storage} from './trust.js';
import {runCli} from './providers.js';
import {track,budget} from './usage.js';
import {workers} from './planner.js';

const valid=id=>/^[a-f0-9]{12}$/.test(id);
function alive(pid){
  if(!Number.isInteger(pid)||pid<=0)return false;
  try{process.kill(pid,0);return true;}catch(e){return e.code==='EPERM';}
}
function persist(file,data){
  const tmp=file+'.'+randomUUID();
  fs.writeFileSync(tmp,JSON.stringify({...data,updated:Date.now()}),{flag:'wx',mode:0o600,flush:true});
  fs.renameSync(tmp,file);
}
export function read(file){
  const task=JSON.parse(fs.readFileSync(file,'utf8'));
  if(task.state==='진행'&&!alive(task.pid))task.state='중단';
  if(task.state==='대기'&&Date.now()-task.updated>30000)task.state='중단';
  return task;
}
function location(cwd,id){
  if(!valid(id))throw Error('작업 ID를 확인하세요.');
  return path.join(storage(cwd,'queue'),id+'.json');
}
function launch(cwd,id){
  const child=spawn(process.execPath,[fileURLToPath(new URL('../bin/ollacode.js',import.meta.url)),'queue-worker',id],
    {cwd,stdio:'ignore',windowsHide:true,detached:true});
  return new Promise((resolve,reject)=>{
    child.once('error',reject);
    child.once('spawn',()=>{child.unref();resolve();});
  });
}
export async function queue(cwd,input='list',options={}){
  const [action,id]=input.trim().split(/\s+/);
  const dir=storage(cwd,'queue');
  if(action==='list'){
    if(!fs.existsSync(dir))return '작업 없음';
    return fs.readdirSync(dir).filter(f=>/^[a-f0-9]{12}\.json$/.test(f)).map(f=>{
      try{return read(path.join(dir,f));}catch{return {id:f,state:'기록 오류',reports:{}};}
    }).sort((a,b)=>b.updated-a.updated).map(t=>t.id+' · '+t.state+' · '+Object.keys(t.reports).length+'/3').join('\n')||'작업 없음';
  }
  const create=action==='add',key=create?randomUUID().replaceAll('-','').slice(0,12):id;
  const file=location(cwd,key);
  if(create)fs.mkdirSync(dir,{recursive:true,mode:0o700});
  const t=create?{id:key,goal:input.slice(3).trim(),models:options.models??{},reports:{},limit:budget()}:read(file);
  if(action==='show')return clean([t.state,t.goal,...Object.entries(t.reports).map(([k,v])=>k+' · '+v),...Object.values(t.errors||{})].join('\n'));
  if(action==='cancel'){
    if(['진행','대기'].includes(t.state))fs.writeFileSync(file+'.stop','stop');
    return key+' · '+t.state;
  }
  if(!create&&(action!=='resume'||!['중단','취소','실패'].includes(t.state)))throw Error('실패·중단·취소한 작업만 재개할 수 있습니다.');
  if(!t.goal)throw Error('/queue add 검토 요청');
  const lock=file+'.launch';
  if(fs.existsSync(lock)&&Date.now()-fs.statSync(lock).mtimeMs>30000&&!alive(Number(fs.readFileSync(lock,'utf8'))))fs.rmSync(lock,{force:true});
  fs.writeFileSync(lock,String(process.pid),{flag:'wx'});
  try{
    if(!create&&!['중단','취소','실패'].includes(read(file).state))throw Error('이미 시작됨');
    fs.rmSync(file+'.stop',{force:true});
    t.started=Date.now();t.state='대기';t.errors={};persist(file,t);
    await (options.launch??launch)(cwd,key);
  }finally{fs.rmSync(lock,{force:true});}
  return key;
}
export async function work(cwd,id,run=runCli){
  const file=location(cwd,id),t=read(file);
  if(t.state!=='대기')throw Error('대기 중인 작업이 아닙니다.');
  const ac=new AbortController();
  t.pid=process.pid;t.state='진행';persist(file,t);
  const check=()=>{if(fs.existsSync(file+'.stop'))ac.abort();};
  const timer=setInterval(check,300);
  const previous=budget();budget(t.limit);
  try{
    check();
    await track(cwd,'queue '+id,async()=>{
      await Promise.all(workers.filter(p=>!t.reports[p]).map(async provider=>{
        try{
          ac.signal.throwIfAborted();
          const result=await run(provider,{cwd,signal:ac.signal,model:t.models[provider],access:'read',
            prompt:'Read-only review. No edits, delegation or shell. Focus on '+({claude:'design',codex:'implementation',antigravity:'edge cases'})[provider]+'. '+t.goal});
          t.reports[provider]=clean(result.text);
        }catch(e){t.errors[provider]=provider+' · '+e.message;}
        persist(file,t);
      }));
      ac.signal.throwIfAborted();
      if(Object.keys(t.errors).length)throw Error('일부 검토 실패');
    });
    t.state='완료';
  }catch{t.state=ac.signal.aborted?'취소':'실패';}
  finally{clearInterval(timer);budget(previous);persist(file,t);}
  return t.state;
}
