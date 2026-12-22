import fs from 'node:fs';
import path from 'node:path';
import {randomUUID} from 'node:crypto';
import {privateDirectory} from './privacy.js';
import {storage} from './trust.js';
import {seal,unseal} from './vault.js';
import {mask} from './guard.js';
import {oneLine} from './ui.js';

export class Pending {
  items=[];
  paused=false;
  take(){
    if(this.paused&&!this.priority)return;
    this.priority=false;
    const next=this.items.shift();
    if(!this.items.length)this.paused=false;
    return next;
  }
  stop(reason){
    if(reason==='all')this.items.length=0;
    this.priority=reason==='priority';
    if(!this.priority)this.paused=this.items.length>0;
  }
  change(action,index,text){
    if(action==='clear'){this.priority=false;this.items.length=0;this.paused=false;return;}
    if(action==='resume'||action==='pause'){this.paused=action==='pause';return;}
    if(!Number.isInteger(index)||index<0||index>=this.items.length)throw Error('예약 번호를 확인하세요.');
    if(action==='edit'){
      if(!text?.trim()||/^[!#/]/.test(text.trim()))throw Error('명령 대신 대화 요청을 입력하세요.');
      this.items[index]=text.trim();
    }else if(action==='remove')this.items.splice(index,1);
    else if(action==='first')this.items.unshift(...this.items.splice(index,1));
    else throw Error('/pending [pause|resume|clear|first 번호|remove 번호|edit 번호 요청]');
    if(!this.items.length)this.paused=false;
  }
  async manage(editor,arg){
    if(arg){
      const [,action,n,text]=arg.match(/^(\S+)(?:\s+(\d+))?(?:\s+([\s\S]*))?$/)??[];
      return this.change(action,Number(n)-1,text);
    }
    while(this.items.length){
      const i=await editor.select('예약 요청 · 선택해 수정 또는 이동',[
        {label:'순서대로 실행'},...this.items.map(s=>({label:oneLine(s,100)})),{label:'전체 삭제'}],{initial:1});
      if(i<0)return;
      if(i===0)return this.change('resume');
      if(i>this.items.length){
        if(await editor.select('예약을 모두 지울까요?',[{label:'취소'},{label:'삭제'}])===1)this.change('clear');
        continue;
      }
      const action=await editor.select(oneLine(this.items[i-1]),['수정','맨 앞으로','삭제'].map(label=>({label})));
      if(action===0){
        const value=await editor.readLine({prompt:()=>'수정 › ',initial:this.items[i-1],history:[],keepTypeahead:false});
        if(value)this.change('edit',i-1,value);
      }else if(action>0)this.change(action===1?'first':'remove',i-1);
    }
  }
}

// One encrypted recovery record per process. Never replay a request on startup.
export class Recovery {
  constructor(cwd){
    this.dir=storage(cwd,'recovery');
    this.file=path.join(this.dir,randomUUID()+'.pending');
  }
  save(request,items,session,closed=false){
    if(!request&&!items.length){if(fs.existsSync(this.file))fs.unlinkSync(this.file);return;}
    privateDirectory(this.dir);
    const data={request:mask(request),items:items.map(mask),session,pid:closed?null:process.pid,time:Date.now()};
    const tmp=this.file+'.tmp';
    fs.writeFileSync(tmp,seal(JSON.stringify(data),this.file),{mode:0o600,flush:true});
    fs.renameSync(tmp,this.file);
  }
  list(){
    if(!fs.existsSync(this.dir))return [];
    const records=[];
    for(const name of fs.readdirSync(this.dir).filter(n=>n.endsWith('.pending'))){
      const file=path.join(this.dir,name);
      if(file===this.file)continue;
      const raw=fs.readFileSync(file,'utf8');
      if(!raw.startsWith('olla1.'))continue;
      const info=JSON.parse(unseal(raw,file));
      if(info.pid){
        try{process.kill(info.pid,0);continue;}catch(e){if(e.code!=='ESRCH')continue;}
      }
      records.push({...info,file});
    }
    return records.sort((a,b)=>b.time-a.time);
  }
}
