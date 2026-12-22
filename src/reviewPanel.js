import {splitHunks,chooseHunks} from './hunks.js';
import {strWidth,fitWidth,cyan,green,red,gray} from './ui.js';
import {stripVTControlCharacters as clean} from 'node:util';
import {compactPath} from './guide.js';

export function splitPatch(text){
  return text.split(/(?=^diff --git )/m).filter(Boolean);
}

// A choice is always a set of original file patches. Never parse display labels as paths.
export async function pickPatch(editor,text){
  const parts=splitPatch(text);
  if(!parts.length||parts.some(x=>!x.startsWith('diff --git ')))throw Error('파일 패치 형식 오류');
  const keep=new Map();
  const labels=parts.map(x=>clean(x.split('\n',1)[0].slice(11)));
  let initial=0;
  for(;;){
    const n=await editor.select('파일별 적용 · 파일을 열어 승인 또는 제외',[
      {label:'선택 완료 ('+keep.size+'/'+parts.length+')',hint:'선택 파일만 최종 검토'},
      ...labels.map((label,i)=>({label:(keep.has(i)?'✓ ':'○ ')+label}))
    ],{initial});
    if(n<0)return null;
    if(!n){if(keep.size)return parts.map((_,i)=>keep.get(i)||'').join('');return null;}
    initial=n;
    const i=n-1;
    await fullDiff(editor,parts[i],labels[i]);
    const decision=await editor.select('이 파일을 포함할까요?',[
      {label:'제외'},{label:'포함'},...(splitHunks(parts[i])?[{label:'구간별 선택'}]:[])
    ],{initial:keep.has(i)?1:0});
    if(decision===2){
      const picked=await chooseHunks(editor,parts[i],fullDiff);
      if(picked!==undefined){if(picked)keep.set(i,picked);else keep.delete(i);}
    }
    if(decision===1)keep.set(i,parts[i]);
    if(decision===0)keep.delete(i);
  }
}

export async function fullDiff(editor,text,title='Git 변경',interactive=false){
  const out=editor.out;
  const files=Array.isArray(text)?text:null;
  if(!out?.isTTY)return editor.viewLines(title,files?files.flatMap(f=>[f.name+f.stats,...f.lines]):text.split(/\r?\n/),{diff:true});
  const sections=files??splitPatch(text);
  if(!sections.length)return;
  const prev=editor.handler,redraw=editor.redraw;
  editor.clearRegion();
  if(!out.ollacodeScreen)out.write('\x1b[?1049h\x1b[H');
  try{
    return await new Promise(resolve=>{
      let selected=0,file=0,offset=0,col=0,rows;
      function render(){
        const w=editor.cols-1,h=Math.max(1,editor.bodyRows-4);
        rows??=clean(files?files[file].lines.join('\n')||'변경 없음':sections[file]).replace(/\t/g,'    ').split(/\r?\n/);
        offset=Math.min(Math.max(0,rows.length-h),Math.max(0,offset));
        selected=Math.max(offset,Math.min(selected,offset+h-1,rows.length-1));
        const body=rows.slice(offset,offset+h).map((row,i)=>{
          const style=/^(diff |@@|--- |\+\+\+ )/.test(row)?cyan:/^(?:\s*\d+ )?\+/.test(row)?green:/^(?:\s*\d+ )?-/.test(row)?red:gray;
          const value=style(fitWidth(row.slice(col),w));
          return interactive&&offset+i===selected?'\x1b[7m'+value+'\x1b[27m':value;
        });
        const position=' · 파일 '+(file+1)+'/'+sections.length+' · 줄 '+(offset+1)+'–'+Math.min(offset+h,rows.length)+'/'+rows.length;
        const stats=files?files[file].stats:'';
        const name=clean(files?files[file].name:title).replace(/[\r\n]/g,' ');
        const head=compactPath(name,Math.max(4,w-strWidth(position+stats)));
        editor.draw([fitWidth(cyan(head)+stats+position,w),
          ...body,gray(fitWidth(interactive?'↑↓ 줄 · R 수정 요청 · U 파일 복원 · Tab 파일 · Esc 닫기':'Tab 파일 · N/P 변경 · ↑↓ PgUp/PgDn · ←→ 가로 · Esc 닫기',w))]);
      }
      editor.redraw=render;
      editor.handler=(_,k)=>{
        const step=Math.max(1,editor.bodyRows-4);
        if(['escape','return','q'].includes(k.name)||k.ctrl&&k.name==='c')return resolve();
        if(k.name==='tab'){file=(file+(k.shift?-1:1)+sections.length)%sections.length;rows=null;selected=offset=col=0;}
        if(interactive&&['r','u'].includes(k.name))return resolve({file,row:selected,action:k.name==='r'?'request':'restore'});
        if(interactive&&['up','down'].includes(k.name)){
          selected+=k.name==='up'?-1:1;offset=Math.min(selected,Math.max(offset,selected-step+1));return render();
        }
        if(k.name==='up')offset--;
        if(k.name==='down')offset++;
        if(k.name==='wheel')offset-=k.delta;
        if(k.name==='home')offset=col=0;
        if(k.name==='end')offset=rows.length;
        if(k.name==='left')col=Math.max(0,col-12);
        if(k.name==='right')col+=12;
        if(k.name==='pageup')offset-=step;
        if(k.name==='pagedown')offset+=step;
        if(['n','p'].includes(k.name)){
          const d=k.name==='n'?1:-1;
          for(let i=offset+d;i>=0&&i<rows.length;i+=d)if(rows[i].startsWith('@@')){offset=i;break;}
        }
        render();
      };
      render();
    });
  }finally{
    editor.clearRegion();if(!out.ollacodeScreen)out.write('\x1b[?1049l');
    editor.handler=prev;editor.redraw=redraw;redraw?.();
  }
}

export function progressRows(data,now=Date.now()){
  return Object.entries(data.workers).map(([role,w])=>{
    const seconds=Math.floor(((w.ended||now)-w.started)/1000);
    const label=w.error?'✗ 실패':w.ended?'✓ 완료':'◐ 실행';
    return [label,role,w.model,w.effort,seconds+'초',w.tokens==null?'토큰 —':w.tokens+' 토큰'].filter(Boolean).join('  ');
  });
}

export function monitorTeam(editor,send){
  let draft=null,notice="";
  let current,selected=0,paused=false,inspect=false;
  const previous=editor.handler;
  const render=()=>{
    if(!current||paused)return;
    const rows=progressRows(current.data);
    if(!rows.length)return;
    const {data,id}=current;
    const name=Object.keys(data.workers)[selected%rows.length];
    const w=editor.cols-1;
    const detail=inspect?data.workers[name].changes:data.plan[name]?.task;
    editor.draw([cyan('TEAM  '+id+'  ·  '+data.status+' · 완료 '+Object.values(data.workers).filter(x=>x.ended&&!x.error).length+'/'+Object.keys(data.plan??data.workers).length),...rows.map((r,i)=>(i===selected%rows.length?'› ':'  ')+r),
      gray(clean(detail||'변경 집계 대기 중').replace(/\s+/g,' ')),gray(draft!==null?'→ '+name+' '+draft:(notice||'Tab 전환 · D 변경 · I 추가 지시 · P 우선 요청 · Esc 중단'))].map(x=>fitWidth(x,w)));
  };
  const timer=setInterval(render,1000);
  editor.handler=(s,k)=>{
    if(!paused&&send&&current?.data.status==='작업 중'){
      if(draft!==null){
        if(k.name==='escape'||k.ctrl&&k.name==='c')draft=null;
        else if(k.name==='return'){
          const names=Object.keys(current.data.workers);
          try{notice=send(current.id,names[selected%names.length],draft);}catch(e){notice=e.message;}
          draft=null;
        }else if(k.name==='backspace')draft=Array.from(draft).slice(0,-1).join('');
        else if(s&&!k.ctrl&&!k.meta)draft=(draft+s.replace(/[\x00-\x1f]/g,' ')).slice(0,1000);
        render();return;
      }
      if(!k.ctrl&&['i','p'].includes(k.name)){notice='';draft=k.name==='p'?'우선 처리 요청 · ':'';render();return;}
    }
    if(!paused&&k.name==='tab'){selected++;render();}
    else if(!paused&&k.name==='d'){inspect=!inspect;render();}
    else previous?.(s,k);
  };
  return {
    update(id,data){current={id,data};render();},
    report(msg){editor.clearRegion();editor.printAbove(msg);render();},
    pause(value){paused=value;if(value)editor.clearRegion();else render();},
    close(){clearInterval(timer);editor.clearRegion();editor.handler=previous;}
  };
}

export function logRow(label,value,summary='',cols=process.stdout.columns||80){
  const safe=s=>clean(String(s??'')).replace(/[\s\x00-\x1f\x7f]+/g,' ').trim();
  const prefix='  '+safe(label)+'  ';
  const suffix=summary?'  '+safe(summary):'';
  const width=Math.max(1,cols-2);
  const body=fitWidth(safe(value),Math.max(1,width-strWidth(prefix+suffix)));
  return fitWidth(prefix+body+suffix,width);
}
