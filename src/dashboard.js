import {tasks} from './service.js';
import {read as readJob} from './queue.js';
import path from 'node:path';
import fs from 'node:fs';
import {stripVTControlCharacters as strip} from 'node:util';
import {storage} from './trust.js';
import {cyan,gray,fitWidth,green,yellow} from './ui.js';

export function cards(root,jobs){
  const all=jobs.jobs.map(j=>({title:'#'+j.id+' '+j.title,state:j.state,started:j.start,ended:j.end,lines:j.lines}));
  for(const t of tasks(root))all.push({title:t.id+' '+t.goal,state:t.state,started:t.started||t.created,ended:t.ended,lines:t.lines});
  const queueDir=storage(root,'queue');
  if(fs.existsSync(queueDir))for(const f of fs.readdirSync(queueDir)){
    if(!/^[a-f0-9]{12}\.json$/.test(f))continue;
    try{
      const job=readJob(path.join(queueDir,f));
      all.push({title:job.id+' '+job.goal,state:job.state,started:job.started,
        ended:['진행','대기'].includes(job.state)?null:job.updated,
        lines:[...Object.values(job.reports),...Object.values(job.errors)]});
    }catch{all.push({title:f,state:'기록 오류',started:0,lines:['작업 기록을 읽을 수 없습니다.']});continue;}
  }
  const store=storage(root,'teams');
  if(fs.existsSync(store))for(const id of fs.readdirSync(store)){
    try{
      const file=path.join(store,id,'state.json');
      const data=JSON.parse(fs.readFileSync(file,'utf8'));
      for(const [name,task] of Object.entries(data.workers||{})){
        const state=task.error?'실패':task.ended?data.status:'작업 중';
        all.push({title:id+' '+name,state,started:task.started,ended:task.ended,
          lines:[[task.model,task.effort,task.tokens==null?'토큰 —':task.tokens+' 토큰'].filter(Boolean).join(' · '),task.changes,data.plan?.[name]?.task,task.error,data.reports?.[name],data.reports?.review].filter(Boolean)});
      }
    }catch{all.push({title:id,state:'기록 오류',started:0,lines:['팀 기록을 다시 확인하세요.']});}
  }
  return all.sort((a,b)=>b.started-a.started);
}
export function dashboard(editor,root,jobs){
  const previous=editor.handler, redraw=editor.redraw;
  let index=0,offset=0;
  return new Promise(resolve=>{
    function render(){
      const list=cards(root,jobs),w=editor.cols-1,h=Math.max(5,editor.bodyRows-1);
      const count=Math.min(list.length,Math.max(1,Math.floor(h/3)));
      index=Math.min(Math.max(0,index),Math.max(0,list.length-1));
      const start=Math.max(0,index-count+1);
      const rows=[cyan('Ollacode  /  작업 '+list.length)];
      for(const [i,c] of list.slice(start,start+count).entries()){
        const selected=i+start===index;
        const line=(selected?'❯ ':'  ')+c.state+' · '+Math.max(0,Math.floor(((c.ended||Date.now())-c.started)/1000))+'s · '+strip(c.title).replace(/[\r\n]/g,' ');
        rows.push(selected?cyan(line):line);
      }
      rows.push(gray('─'.repeat(w)));
      const lines=strip(list[index]?.lines.join('\n')||'작업 결과 대기 중').split(/\r?\n/);
      const height=Math.max(1,h-rows.length-1);
      offset=Math.max(0,Math.min(offset,lines.length-height));
      rows.push(...lines.slice(offset,offset+height),gray('↑↓ 작업 변경 · PgUp/PgDn 출력 이동 · Esc 닫기'));
      editor.draw(rows.map(s=>fitWidth(s,w)),rows.length-1,0);
    }
    const timer=setInterval(render,1000);
    editor.handler=(_,k)=>{
      if(['escape','q','return'].includes(k.name)||(k.ctrl&&k.name==='c')){
        clearInterval(timer);editor.clearRegion();editor.handler=previous;editor.redraw=redraw;resolve();return;
      }
      if(k.name==='up'||k.name==='down'){index+=k.name==='up'?-1:1;offset=0;}
      if(k.name==='pageup'||k.name==='pagedown')offset+=k.name==='pageup'?-3:3;
      if(k.name==='wheel')offset-=k.delta;
      render();
    };
    editor.redraw=render;render();
  });
}
export function highlight(s){
  return s.replace(/(\/\/.*|^\s*#.*)|("[^"]*"|'[^']*')|\b(const|let|var|class|function|import|from|export|return|async|await|if|else|for|while|def|func|type|true|false|null|\d+)\b/g,
    (word,comment,string)=>comment?gray(word):string?green(word):yellow(word));
}
