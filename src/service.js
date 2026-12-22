import fs from 'node:fs';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {fileURLToPath} from 'node:url';
import {randomUUID} from 'node:crypto';
import {setTimeout as wait} from 'node:timers/promises';
import {stripVTControlCharacters as clean} from 'node:util';
import {storage} from './trust.js';
import {track} from './usage.js';
import {post} from './mailbox.js';
import {team} from './team.js';
import {isolation} from './runtime.js';
import {mask} from './guard.js';

function running(dir){
  try{
    const pid=Number(fs.readFileSync(path.join(dir,'pid'),'utf8'));
    if(!Number.isInteger(pid)||pid<=0)return false;
    process.kill(pid,0);return pid;
  }catch(e){return e.code==='EPERM';}
}
const valid=id=>/^[a-f0-9]{12}$/.test(id);
const read=f=>JSON.parse(fs.readFileSync(f,'utf8'));
function save(f,obj){
  const tmp=f+'.'+randomUUID();
  fs.writeFileSync(tmp,JSON.stringify(obj),{flag:'wx',mode:0o600,flush:true});
  fs.renameSync(tmp,f);
}
export function tasks(root){
  const dir=storage(root,'service');
  if(!fs.existsSync(dir))return [];
  return fs.readdirSync(dir).filter(f=>/^[a-f0-9]{12}\.json$/.test(f)).flatMap(f=>{
    try{
      const t=read(path.join(dir,f));
      if(t.state==='진행'&&!running(dir))t.state='중단';
      return [t];
    }catch(e){console.error('서비스 작업 기록 오류 · '+f+' · '+(e.code||'형식 확인'));return [];}
  }).sort((a,b)=>a.created-b.created);
}
export async function service(root,input='status'){
  const dir=storage(root,'service'),stop=path.join(dir,'stop');
  fs.mkdirSync(dir,{recursive:true,mode:0o700});
  const [action,id,...rest]=input.trim().split(/\s+/);
  if(action==='autostart'){
    const {startup}=await import('./autostart.js');
    return startup(root,id);
  }
  const pid=running(dir);
  if(action==='status')return [pid?'실행 중 '+pid:'서버 꺼짐',...tasks(root).map(t=>t.id+' · '+t.state+' · '+(t.team||'')+' '+t.goal.slice(0,80))].join('\n');
  if(action==='stop'){if(pid)fs.writeFileSync(stop,'stop');return '현재 작업 후 서버 종료';}
  if(action==='start'){
    if(pid)return '이미 실행 중 '+pid;
    const child=spawn(process.execPath,[fileURLToPath(new URL('../bin/ollacode.js',import.meta.url)),'service-worker'],{cwd:root,windowsHide:true,stdio:'ignore',detached:true});
    await new Promise((ok,no)=>{child.once('error',no);child.once('spawn',ok);});
    child.unref();
    for(let n=0;n<100;n++){if(running(dir))return '서버 시작 '+running(dir);await wait(100);}
    throw Error('서버 시작 실패');
  }
  if(action==='submit'){
    const goal=input.trim().slice(6).trim();
    if(goal.split('|').length!==3||goal.split('|').some(s=>!s.trim()))throw Error('service submit 작업A | 작업B | 작업C');
    const key=randomUUID().slice(-12);
    save(path.join(dir,key+'.json'),{id:key,state:'대기',goal:mask(goal),isolation:isolation(),created:Date.now(),lines:[]});
    return key;
  }
  if(!valid(id))throw Error('service start | stop | status | submit A | B | C | show ID | send ID 지시 | cancel ID | retry ID');
  const file=path.join(dir,id+'.json'),task=read(file);
  if(action==='show')return clean([task.state,task.goal,...task.lines].join('\n'));
  if(action==='cancel'){fs.writeFileSync(file+'.cancel','cancel');return '취소 요청';}
  if(action==='send'&&rest.length&&['대기','진행'].includes(task.state)){
    fs.appendFileSync(file+'.messages',mask(rest.join(' ')).slice(0,1500)+'\n',{mode:0o600});
    if(task.team){
      try{return post(root,task.team,'all',rest.join(' '));}catch{/* review may have started */}
    }
    return '다음 모델 호출에서 전달';
  }
  if(action==='retry'&&(['실패','취소'].includes(task.state)||(!pid&&task.state==='진행')))
    return service(root,'submit '+task.goal);
  throw Error('작업 상태나 명령 확인 필요');
}
export function recoveryState(task,teamStatus,cancelled){
  if(cancelled)return {state:'취소',reason:'중단 전 취소 요청 확인'};
  if(teamStatus==='적용 대기')return {state:'검토 완료',reason:'기존 검토 결과 복구 · /team show '+task.team};
  if(!task.team&&!task.recovered)return {state:'대기',recovered:true,reason:'작업 배정 전 중단 · 1회 복구'};
  return {state:'실패',reason:'작업 보존 · '+(task.team?'/team show '+task.team:'service retry '+task.id)};
}
export async function serve(root,models,runTeam=team,idleMs=1800000){
  const dir=storage(root,'service'),lock=path.join(dir,'pid'),stop=path.join(dir,'stop');
  fs.mkdirSync(dir,{recursive:true,mode:0o700});
  if(running(dir))throw Error('이미 실행 중');
  if(fs.existsSync(lock)){
    if(Date.now()-fs.statSync(lock).mtimeMs<2000)throw Error('서버 시작 중');
    fs.unlinkSync(lock);
  }
  fs.writeFileSync(lock,String(process.pid),{flag:'wx'});
  try{
    fs.rmSync(stop,{force:true});
    for(const t of tasks(root))if(t.state==='진행'){
      const file=path.join(dir,t.id+'.json');
      const teamState=t.team&&/^[a-f0-9]{8}-[a-f0-9]{3}$/.test(t.team)
        ?path.join(storage(root,'teams'),t.team,'state.json'):null;
      let state=null;
      try{if(teamState&&fs.existsSync(teamState))state=read(teamState).status;}catch{/* preserve corrupt snapshots for manual recovery */}
      const cancelled=fs.existsSync(file+'.cancel');
      const next=recoveryState(t,state,cancelled);
      save(file,{...t,...next,lines:[...t.lines,next.reason]});
    }
    let last=Date.now();
    while(!fs.existsSync(stop)&&Date.now()-last<idleMs){
      const t=tasks(root).find(t=>t.state==='대기');
      if(!t){await wait(500);continue;}
      const file=path.join(dir,t.id+'.json'),ac=new AbortController();
      if((t.isolation||'native')!==isolation()){
        save(file,{...t,state:'실패',lines:[...t.lines,'격리 모드가 달라 시작하지 않음']});continue;
      }
      const cancel=()=>{if(fs.existsSync(file+'.cancel'))ac.abort();};
      const timer=setInterval(cancel,300);
      const report=s=>{
        if(/^[a-f0-9]{8}-[a-f0-9]{3} ·/.test(s))t.team=s.slice(0,12);
        t.lines.push(clean(mask(s)).slice(0,2000));if(t.lines.length>200)t.lines.shift();save(file,t);
      };
      t.state='진행';t.started=Date.now();save(file,t);
      try{
        cancel();ac.signal.throwIfAborted();
        const messages=()=>fs.existsSync(file+'.messages')?fs.readFileSync(file+'.messages','utf8').slice(-4500):'';
        await track(root,'service '+t.id,()=>runTeam(root,'start '+t.goal,{signal:ac.signal,models,fallback:true,confirm:async()=>true,report,messages}));
        t.state='검토 완료';
      }catch(e){t.state=ac.signal.aborted?'취소':'실패';report(e.message);}
      finally{clearInterval(timer);last=t.ended=Date.now();save(file,t);}
    }
  }finally{fs.rmSync(lock,{force:true});}
}
