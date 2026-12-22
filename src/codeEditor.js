import {highlight} from './dashboard.js';
import fs from 'node:fs';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { cyan, gray, fitWidth, strWidth } from './ui.js';

export function openBuffer(cwd, name) {
  if (!name) throw Error('/edit 파일경로');
  const root = fs.realpathSync(cwd), file = path.resolve(root, name);
  function check() {
    const parent = path.relative(root, fs.realpathSync(path.dirname(file)));
    const stat = fs.lstatSync(file, { throwIfNoEntry:false });
    if (parent.split(path.sep)[0] === '..' || path.isAbsolute(parent) || (stat && !stat.isFile()))
      throw Error('프로젝트 내부의 일반 파일만 편집할 수 있습니다.');
    if (stat?.size > 8*1024*1024) throw Error('편집 한도는 8 MiB입니다.');
    return stat;
  }
  let bytes = check() ? fs.readFileSync(file) : null;
  const raw = bytes?.toString('utf8') || '';
  if (raw.includes('\0') || (bytes && !Buffer.from(raw).equals(bytes))) throw Error('UTF-8 텍스트만 지원합니다.');
  const bom = raw.startsWith('\ufeff') ? '\ufeff' : '';
  const eol = raw.includes('\r\n') ? '\r\n' : '\n';
  if (raw.replaceAll(eol,'').match(/[\r\n]/)) throw Error('줄바꿈 형식이 혼합된 파일입니다.');
  return { text: raw.slice(bom.length).replaceAll(eol,'\n'), save(text) {
    const stat = check();
    if (bytes ? !stat || !bytes.equals(fs.readFileSync(file)) : stat) throw Error('외부 변경 감지 · 저장을 중단했습니다.');
    const next = Buffer.from(bom + text.replaceAll('\n', eol));
    if (next.length > 8*1024*1024) throw Error('편집 한도는 8 MiB입니다.');
    const temp = file + '.' + randomUUID();
    fs.writeFileSync(temp, next, { flag:'wx', mode:stat?.mode });
    try { fs.renameSync(temp,file); } finally { fs.rmSync(temp,{force:true}); }
    bytes = next;
    this.text = text;
  }};
}

const clean = s => s.replace(/\t/g,'    ').replace(/[\x00-\x1f\x7f-\x9f]/g,'·');
export async function editFile(editor, cwd, name) {
  const doc = openBuffer(cwd, name);
  let rows = doc.text.split('\n'), y=0, x=0, top=0, message='', discard=false;
  let mode='',query='',lastQuery='';
  function find(needle){
    if(!needle)return;
    lastQuery=needle;
    for(let i=0;i<=rows.length;i++){
      const line=(y+i)%rows.length;
      const start=i===0?chars().slice(0,x+1).join('').length:0;
      const at=rows[line].indexOf(needle,start);
      if(at>=0){ y=line;x=Array.from(rows[y].slice(0,at)).length;message='찾음 · F3 다음';return; }
    }
    message='검색 결과 없음';
  }
  const history = [];
  const before = editor.handler, redraw = editor.redraw;
  const chars = () => Array.from(rows[y]);
  const height = () => Math.max(1,(editor.bodyRows || editor.out.rows || 24)-4);
  function paint() {
    const width=editor.cols-1, h=height();
    top=Math.max(0,Math.min(y,Math.max(top,y-h+1)));
    const gutter=String(rows.length).length+2;
    let prefix=clean(chars().slice(0,x).join(''));
    const cut=Math.max(0,strWidth(prefix)-(width-gutter-2));
    const crop = s => {
      if (!cut) return s;
      let n=0, i=0;
      for (const c of s) { if (n>=cut) break; n+=strWidth(c); i+=c.length; }
      return s.slice(i);
    };
    const lines=rows.slice(top,top+h).map((s,i)=>gray(String(top+i+1).padStart(gutter-2)+'  ')+fitWidth(highlight(crop(clean(s)).slice(0,width*4)),width-gutter));
    editor.draw([cyan(fitWidth(clean(name)+'  '+(doc.text===rows.join('\n')?'':'● ')+(y+1)+':'+(x+1),width)),
      ...lines,gray(fitWidth(mode?mode+' › '+clean(query):message || 'Ctrl+S 저장 · Ctrl+Z 취소 · Ctrl+F 검색 · Ctrl+G 줄 · Esc 닫기',width))],1+y-top,gutter+strWidth(crop(prefix)));
  }
  try {
    await new Promise((resolve,reject)=>{
      editor.redraw=paint;
      editor.handler=(s,k)=>{
        try {
          if(mode){
            if(k.name==='escape')mode='';
            else if(k.name==='return'){
              if(mode==='검색')find(query||lastQuery);
              else if(/^\d+$/.test(query)&&Number(query)>0){y=Math.min(rows.length,Number(query))-1;x=0;}
              mode='';
            }else if(k.name==='backspace')query=Array.from(query).slice(0,-1).join('');
            else if(s&&!k.ctrl&&!k.meta&&!s.startsWith('\x1b'))query+=s;
            paint();return;
          }
          if(k.ctrl&&['f','g'].includes(k.name)){mode=k.name==='f'?'검색':'줄';query='';discard=false;paint();return;}
          if(k.name==='f3'){find(lastQuery);paint();return;}
          const a=chars();
          const close=k.name==='escape'||(k.ctrl && k.name==='c');
          if (close && (discard || doc.text===rows.join('\n'))) return resolve();
          discard=close; message='';
          if (close) message='저장하지 않고 닫으려면 Esc를 다시 누르세요.';
          else if (k.ctrl && k.name==='s') {
            try { doc.save(rows.join('\n')); message='저장됨'; } catch(e) { message=e.message; }
          } else if (k.ctrl && k.name==='z') {
            if (history.length) ({rows,y,x}=history.pop());
          } else if (k.name==='home') x=0;
          else if (k.name==='end') x=a.length;
          else if (k.name==='left') { if (x) x--; else if (y) { y--; x=chars().length; } }
          else if (k.name==='right') { if (x<a.length) x++; else if (y<rows.length-1) { y++; x=0; } }
          else if(k.name==='wheel'){
            y=Math.min(rows.length-1,Math.max(0,y-k.delta));
            x=Math.min(x,chars().length);
          }
          else if (['up','down','pageup','pagedown'].includes(k.name)) {
            y=Math.min(rows.length-1,Math.max(0,y+(k.name.endsWith('up')?-1:1)*(k.name.startsWith('page')?height():1)));
            x=Math.min(x,chars().length);
          } else {
            const insert=k.name==='return'?'\n':k.name==='tab'?'\t':k.name==='paste'?s.replace(/\r\n?/g,'\n'):
              !k.ctrl&&!k.meta&&s&&s>=' '?s:null;
            if (insert==null && !['backspace','delete'].includes(k.name)) return;
            history.push({rows:rows.slice(),y,x});
            while(history.length>Math.max(1,Math.min(80,Math.floor(2000000/rows.length))))history.shift();
            if (k.name==='backspace') {
              if (x) { a.splice(--x,1); rows[y]=a.join(''); }
              else if (y) { const line=rows.splice(y--,1)[0]; x=chars().length; rows[y]+=line; }
            } else if (k.name==='delete') {
              if (x<a.length) { a.splice(x,1); rows[y]=a.join(''); }
              else if (y+1<rows.length) rows[y]+=rows.splice(y+1,1)[0];
            } else {
              const parts=(a.slice(0,x).join('')+insert).split('\n');
              x=Array.from(parts.at(-1)).length;
              parts[parts.length-1]+=a.slice(history.at(-1).x).join('');
              rows=rows.slice(0,y).concat(parts,rows.slice(y+1)); y+=parts.length-1;
            }
          }
          paint();
        } catch(e) { reject(e); }
      };
      paint();
    });
  } finally { editor.clearRegion(); editor.handler=before; editor.redraw=redraw; }
}
