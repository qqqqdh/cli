import {PassThrough} from 'node:stream';
import {StringDecoder} from 'node:string_decoder';
import {charWidth,gray,fitWidth} from './ui.js';

// Mouse packets must be consumed before readline interprets their trailing
// digits as keystrokes (including numeric approval shortcuts).
export function mouseInput(input,onWheel){
  const keys=new PassThrough(), decoder=new StringDecoder('utf8');
  let pending='', timer, paste=false;
  function receive(chunk){
    clearTimeout(timer);
    const text=pending+(typeof chunk==='string'?chunk:decoder.write(chunk));
    pending='';
    let start=0;
    for(let i=text.indexOf('\x1b');i>=0;i=text.indexOf('\x1b',i+1)){
      const rest=text.slice(i);
      if(rest.startsWith('\x1b[200~')){paste=true;continue;}
      if(rest.startsWith('\x1b[201~')){paste=false;continue;}
      if(rest.length<64 && ('\x1b[200~'.startsWith(rest)||'\x1b[201~'.startsWith(rest)||
          (!paste && /^\x1b\[(?:<[\d;]*|M.{0,2})$/.test(rest)))){
        pending=rest;
        timer=setTimeout(()=>{
          if(!/^\x1b\[(?:<|M)/.test(pending))keys.write(pending);
          pending='';
        },rest.length<3?15:150);
        break;
      }
      if(paste)continue;
      const match=/^\x1b\[<(\d+);\d+;\d+([Mm])/.exec(rest)??/^\x1b\[M(...)/s.exec(rest);
      if(!match)continue;
      if(i>start)keys.write(text.slice(start,i));
      const button=match[2]?Number(match[1]):match[1].charCodeAt(0)-32;
      if(match[2]!=='m' && (button&~28)===64)onWheel(3);
      if(match[2]!=='m' && (button&~28)===65)onWheel(-3);
      start=i+match[0].length;
      i=start-1;
    }
    const tail=text.slice(start,text.length-pending.length);
    if(tail)keys.write(tail);
  }
  input.on('data',receive);
  return {keys,close(){clearTimeout(timer);input.off('data',receive);keys.destroy();}};
}

// Store only committed display lines, never transient drafts, spinners or approvals.
export class Scrollback {
  constructor(out){this.out=out;this.clear();}
  clear(){this.lines=[];this.size=0;this.offset=0;this.rows=null;this.partial='';}
  append(text){
    const lines=String(text).replace(/\r\n?/g,'\n').replace(/\t/g,'    ')
      .replace(/\x1b(?!\[[\d;]*m)|[\x00-\x09\x0b-\x1a\x1c-\x1f\x7f-\x9f]/g,'').split('\n');
    for(const line of lines){
      this.lines.push(line);
      this.size+=line.length;
      if(this.rows && this.offset){
        const wrapped=this.wrap(line);
        this.offset+=wrapped.length;
        for(const row of wrapped)this.rows.push(row);
      }else this.rows=null;
    }
    while(this.lines.length>6000||this.size>1000000){
      this.size-=this.lines.shift().length;
      this.rows=null;
    }
  }
  wrap(line){
    const rows=[];
    let row='',width=0;
    for(const [ch] of line.matchAll(/\x1b\[[\d;]*m|./gu)){
      const n=ch.length>2?0:charWidth(ch.codePointAt(0));
      if(width+n>this.width){rows.push(row);row='';width=0;}
      row+=ch;width+=n;
    }
    rows.push(row);
    return rows;
  }
  // Repaint the body only. The caller draws its prompt directly below it.
  move(delta,reserved){
    const width=Math.max(1,this.out.columns-1);
    const top=(this.out.statusRows||0)+1;
    const height=this.out.rows-top+1-reserved;
    if(height<2 || !this.lines.length){this.offset=0;return false;}
    if(!this.rows||width!==this.width){
      this.width=width;
      this.rows=this.lines.flatMap(line=>this.wrap(line));
    }
    const max=Math.max(0,this.rows.length-height);
    const next=Math.min(max,Math.max(0,this.offset+delta));
    if(!next&&!this.offset)return false;
    this.offset=next;
    const end=this.rows.length-next;
    const page=this.rows.slice(Math.max(0,end-height),end);
    this.out.write('\x1b['+top+';1H\x1b[J'+page.map(line=>line+'\x1b[0m\r\n').join(''));
    if(!next)this.rows=null;
    return true;
  }
  hint(){
    return gray(fitWidth('  ↑ '+this.offset+'줄 · 휠 아래 / End 최신으로',this.out.columns-1));
  }
}
