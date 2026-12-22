import path from 'node:path';
import {stripVTControlCharacters as clean} from 'node:util';
import {mask} from './guard.js';
import {oneLine} from './ui.js';
import {renderDiff} from './diff.js';

export class Activity {
  rows=[];
  reset(){this.rows=[];this.start=Date.now();this.state='응답 대기';}
  event(name,label,phase){
    if(phase==='start'){
      this.rows.push({name,label:oneLine(clean(mask(String(label??''))),120),phase});
      this.state='작업 중';
    }else if(this.rows.length)this.rows.at(-1).phase=phase;
  }
  finish(state){this.state=state;this.elapsed=Date.now()-this.start;}
  summary(){
    const failed=this.rows.filter(r=>r.phase==='error').length;
    const done=this.rows.filter(r=>r.phase==='done').length;
    const last=this.rows.at(-1);
    return this.state+' · 완료 '+done+' / '+this.rows.length+(failed?' · 실패 '+failed:'')+
      (last?' · '+last.name+' '+last.label:'');
  }
  lines(){return [this.summary(),...this.rows.map(r=>(r.phase==='done'?'✓ ':r.phase==='error'?'✗ ':'● ')+r.name+'  '+r.label)];}
}

export const actions=['home','history','search','logs','progress'];
export function bindKey(current,arg){
  const [key,value,extra]=arg.toLowerCase().split(/\s+/);
  if(!/^f(?:[2-9]|1[012])$/.test(key)||extra||![...actions,'off'].includes(value))
    throw Error('/bind F2~F12 '+actions.join('|')+'|off');
  const map={...current};
  if(value==='off')delete map[key];else map[key]=value;
  return map;
}

export function messagesFor(messages,term='',tools=false){
  const needle=term.toLowerCase();
  return messages.flatMap((m,i)=>{
    if(!(tools?m.role==='tool':['user','assistant'].includes(m.role)) || !m.content)return [];
    const body=clean(mask(String(m.content)));
    const at=body.toLowerCase().indexOf(needle);
    if(at<0)return [];
    return [{label:'#'+i+' '+(m.tool_name??(m.role==='user'?'요청':'답변')),body,
      hint:oneLine(body.slice(Math.max(0,at-16)),100),line:body.slice(0,at).split('\n').length-1}];
  }).reverse();
}

export async function browse(editor,messages,copy,term='',tools=false){
  const prev=editor.handler,redraw=editor.redraw;
  editor.clearRegion();
  let index=0,note='';
  try{
    for(;;){
      if(term===null){
        term=await editor.readLine({history:[],keepTypeahead:false,prompt:()=>tools?'도구 검색 › ':'대화 검색 › '});
        if(term==null)return;
      }
      const entries=messagesFor(messages,term,tools);
      const items=entries.length?entries:[{label:'일치하는 기록이 없습니다.'}];
      const title=tools?'도구 기록':'대화 검색';
      const picked=await editor.select(title+' · Enter 펼치기 · C 복사 · / 검색 '+note,items,
        {initial:index,actionKeys:['c','/']});
      if(picked===-1)return;
      if(picked.key==='/'){term=null;index=0;note='';continue;}
      index=picked.index??picked;
      const item=entries[index];
      if(!item)return;
      if(picked.key==='c'){
        try{await copy(item.body);note='✓ 복사됨';}catch{note='복사 실패';}
      }else await editor.viewLines(item.label+' · Esc 접기',item.body.split('\n'),{startLine:item.line});
    }
  }finally{
    editor.handler=prev;editor.redraw=redraw;redraw?.();
  }
}

export function turnFiles(turn,cwd){
  const byPath=new Map();
  for(const e of turn){
    const item=byPath.get(e.path);
    if(item)item.after=e.after;else byPath.set(e.path,{...e});
  }
  return Array.from(byPath.values(),e=>{
    const d=renderDiff(e.before??'',e.after);
    return {path:e.path,name:path.relative(cwd,e.path).replace(/[\x00-\x1f]/g,' '),
      stats:'  +'+d.added+' −'+d.removed+(d.eolSummary?' · '+d.eolSummary:''),lines:d.fullLines};
  });
}

export function lineRequest(page,row){
  const text=clean(page.lines[row]).trim();
  const match=text.match(/^(\d+)\s+([+-]?)\s*(.*)$/);
  if(!match)throw Error('코드 줄을 선택하세요.');
  return page.name+' '+(match[2]==='-'?'변경 전 ':'변경 후 ')+match[1]+'행 ('+oneLine(match[3],120)+') 수정 요청 · ';
}
