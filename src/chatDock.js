import {fitWidth,strWidth,cyan,gray} from './ui.js';
import {MODE_LABEL,modelBar,promptFooter} from './terminal.js';
import path from 'node:path';
import {pasteParts} from './editor.js';

// Draw in the active screen without switching terminal buffers.
export function watchChat(editor,config,cwd,mode,pending,abort,control={}){
  const out=editor.out, draft=editor.typeahead;
  let pos=Math.min(editor.draftCursor??draft.length,draft.length), rows=0, note='', stopped=false;
  const scroll=out.scrollback;
  const enabled=()=>out.isTTY&&out.rows>=9&&out.columns>=24&&(out.ollacodeScreen||process.env.TERM!=='dumb');
  const clean=s=>s.replace(/[\x00-\x1f\x7f-\x9f]/g,' ');
  const source=()=>draft.map(c=>c.source??c).join('');
  function reset(){
    if(rows)out.write('\x1b7\x1b[1B\r\x1b[J\x1b8');
    rows=0;
  }
  function paint(delta=0){
    if(stopped||editor.handler!==handler)return;
    if(!enabled()){if(scroll)scroll.offset=0;reset();return;}
    const w=editor.cols-1;
    rows=out.rows;
    const title=cyan(' '+mode+'  ')+clean(path.basename(cwd))+'  · '+(config.restricted?'제한 모드':MODE_LABEL[config.permissionMode]??MODE_LABEL.ask);
    let left=clean(draft.slice(Math.max(0,pos-w),pos).join(''));
    while(strWidth(left)>w-6)left=Array.from(left).slice(1).join('');
    const input=' ❯ '+left+cyan('▏')+clean(draft.slice(pos,pos+w).join(''));
    const hints=note?[note.trim()]:[(control.paused?'보류 ':'대기 ')+pending.length,...(w<78?
      ['Esc 중단','Enter 예약','Tab 우선']:['Enter 다음 요청','Tab 중단 후 전송','Esc 중단','Ctrl+U 지우기'])];
    if(pending.length&&!note)hints.splice(1,0,'Ctrl+P 관리','Ctrl+X 전체 취소');
    const lines=[...(out.statusRows?[]:[title,modelBar(config,w).join(' ')]),input,...promptFooter(w,'',hints.map(gray))];
    if(control.activity?.rows.length && editor.bodyRows>=10)lines.unshift(cyan('  '+control.activity.summary()));
    if(scroll && (delta||scroll.offset)){
      const moved=scroll.move(delta,lines.length+1);
      if(scroll.offset)lines[lines.length-1]=scroll.hint();
      else if(moved && scroll.partial)out.write(scroll.partial);
    }
    out.write('\x1bD'.repeat(lines.length)+'\x1b['+lines.length+'A\x1b7'+lines.map(s=>'\x1b[1B\r\x1b[2K'+fitWidth(s,w)+'\x1b[0m').join('')+'\x1b8');
  }
  function handler(s,k){
    if(k.name==='wheel'){paint(k.delta);return;}
    if(scroll?.offset){
      paint(-Infinity);
      if(k.name==='end'||k.name==='escape')return;
    }
    note='';
    if(k.name==='escape'||(k.ctrl&&k.name==='c')){abort('pause');return;}
    if(!enabled())return;
    if(k.ctrl&&k.name==='x'){abort('all');return;}
    if(k.ctrl&&k.name==='p'&&pending.length){
      control.paused=true;
      note='응답 후 /pending 으로 관리 · '+pending.length+'건 보류';
      paint();return;
    }
    if(k.name==='return'||k.name==='enter'||k.name==='tab'){
      const text=source().trim();
      if(text){
        if(/^[!#\/]/.test(text))note=' 명령은 응답 종료 후 직접 실행하세요.';
        else if(pending.length>=8)note=' 대기열이 가득 찼습니다. 초안 유지 중';
        else{
          draft.length=pos=0;
          if(k.name==='tab'){pending.unshift(text);abort('priority');}
          else pending.push(text);
          control.changed?.();
        }
      }
    }else if(k.ctrl&&k.name==='u'){draft.length=pos=0;}
    else if(k.name==='left')pos=Math.max(0,pos-1);
    else if(k.name==='right')pos=Math.min(draft.length,pos+1);
    else if(k.name==='home')pos=0;
    else if(k.name==='end')pos=draft.length;
    else if(k.name==='backspace'&&pos)draft.splice(--pos,1);
    else if(k.name==='delete')draft.splice(pos,1);
    else if(k.name==='paste'||(s&&!k.ctrl&&!k.meta&&!/[\x00-\x1f\x7f]/.test(s))){
      const chars=k.name==='paste'?pasteParts(s):Array.from(s);
      draft.splice(pos,0,...chars);pos+=chars.length;
    }
    paint();
  }
  const prev=editor.handler;
  editor.handler=handler;
  const repaint=()=>paint();
  out.on?.('resize',repaint);
  if(scroll)scroll.resume=()=>{if(scroll.offset)paint(-Infinity);};
  paint();
  out.chatDock=()=>{if(!scroll?.offset)paint();};
  return ()=>{
    if(scroll)delete scroll.resume;
    editor.draftCursor=pos;
    stopped=true;delete out.chatDock;out.off?.('resize',repaint);reset();editor.handler=prev;
  };
}
