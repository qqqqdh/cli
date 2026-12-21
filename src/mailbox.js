import fs from 'node:fs';
import path from 'node:path';
import {stripVTControlCharacters as strip} from 'node:util';
import {randomUUID} from 'node:crypto';
import {workers} from './planner.js';
import {mask} from './guard.js';
import {storage} from './trust.js';

const text=s=>strip(mask(s)).replace(/[\x00-\x1f]/g,' ').slice(0,1400);
const read=f=>{
  const stat=fs.lstatSync(f,{throwIfNoEntry:false});
  if(!stat?.isFile()||stat.nlink!==1||stat.size>32768)return '';
  return fs.readFileSync(f,'utf8');
};
export function post(root,id,to,body){
  if(!/^[\da-f]{8}-[\da-f]{3}$/.test(id)||![...workers,'all'].includes(to)||!body?.trim())
    throw Error('mail 팀ID claude|codex|antigravity|all 메시지');
  const dir=path.join(storage(root,'teams'),id);
  if(JSON.parse(fs.readFileSync(path.join(dir,'state.json'),'utf8')).status!=='작업 중')throw Error('진행 중인 팀이 아닙니다.');
  fs.writeFileSync(path.join(dir,'message-'+randomUUID()),JSON.stringify({to,body:text(body)}),{flag:'wx',mode:0o600});
  return '팀 우편함에 등록 · 읽음 여부는 모델별로 다릅니다.';
}

export function mailbox(dir,id,report){
  const prefix='.ollacode-'+id;
  const seen=new Set(),history=[];
  const file=(who,suffix)=>path.join(dir,who,prefix+suffix);
  function deliver(from,to,body){
    if(![...workers,'all'].includes(to)||!body||history.length>=60)return;
    const line=from+' → '+to+' '+text(body);
    history.push(line);
    for(const name of workers.filter(w=>w===to||to==='all')){
      const dest=file(name,'.inbox');
      if(fs.lstatSync(path.dirname(dest)).isSymbolicLink())throw Error('작업 폴더 링크 거부');
      const tmp=dest+'.'+randomUUID();
      fs.writeFileSync(tmp,read(dest)+line+'\n',{flag:'wx',mode:0o600});
      fs.renameSync(tmp,dest);
    }
    report('메시지 · '+line);
  }
  function sync(){
    for(const m of fs.readdirSync(dir).filter(f=>/^message-[a-f0-9-]{36}$/.test(f))){
      if(seen.has(m))continue;
      const data=read(path.join(dir,m));
      if(!data)continue;
      const {to,body}=JSON.parse(data);
      deliver('user',to,body);seen.add(m);
    }
    for(const name of workers){
      if(fs.lstatSync(path.join(dir,name)).isSymbolicLink())throw Error('작업 폴더 링크 거부');
      const out=read(file(name,'.outbox'));
      for(const row of out.split(/\r?\n/)){
        const match=/^@(claude|codex|antigravity|all) (.+)$/.exec(row);
        if(!match||seen.has(name+row))continue;
        seen.add(name+row);deliver(name,match[1],match[2]);
      }
    }
  }
  const timer=setInterval(()=>{try{sync();}catch(e){report('메시지 오류 · '+e.message);}},400);
  timer.unref();
  return {prefix,history,sync,close(){clearInterval(timer);sync();}};
}
