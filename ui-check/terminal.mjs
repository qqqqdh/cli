import pty from 'node-pty';
import xterm from '@xterm/headless';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {setTimeout as sleep} from 'node:timers/promises';
export {sleep};
const here=path.dirname(fileURLToPath(import.meta.url));
// OLLACODE_UI_EXE lets the same replay run against a later product build.
export const exe=path.resolve(process.env.OLLACODE_UI_EXE??path.join(here,'preview'+(process.platform==='win32'?'.exe':'')));
export function open({cols=80,rows=24,cwd=here,trace,shell}={}){
  const env={...process.env,TERM:'xterm-256color',FORCE_COLOR:'1',...(trace&&{OLLACODE_UI_TRACE:trace})};
  delete env.NO_COLOR;delete env.CI;
  const term=new xterm.Terminal({cols,rows,allowProposedApi:true,scrollback:0});
  const [file,args]=shell==='cmd'?['cmd.exe',`/d /c "echo BEFORE& "${exe}" & echo AFTER& ping -n 2 127.0.0.1 >nul"`]:shell==='powershell'?['powershell.exe',['-NoProfile','-Command',`echo BEFORE; & '${exe}'; echo AFTER; Start-Sleep 1`]]:[exe,[]];
  let raw='',snap='',closed=false,shown=false;const events=[],begin=performance.now();
  const p=pty.spawn(file,args,{name:'xterm-256color',env,cols,rows,cwd,useConpty:true});
  const line=i=>term.buffer.active.getLine(i);
  // The lab drew its caret as text. Here it is the real cursor, so draw it at the
  // cell the terminal reports; a misplaced cursor then fails the same checks.
  const screen=()=>Array.from({length:term.rows},(_,i)=>{
    const l=line(i);if(!l)return '';
    const b=term.buffer.active;
    return shown&&i===b.cursorY?l.translateToString(false,0,b.cursorX)+'▏'+l.translateToString(true,b.cursorX):l.translateToString(true,0,term.cols);
  }).join('\n');
  term.onData(s=>{if(!closed)p.write(s);});
  let pending=0,exited=false;
  p.onData(d=>{const at=performance.now();raw+=d;pending++;
    const cursor=[...raw.slice(-d.length-8).matchAll(/\x1b\[\?25([hl])/g)].at(-1)?.[1];
    term.write(d,()=>{if(cursor)shown=cursor==='h';snap=screen();events.push({at,snap});if(!--pending&&exited)closed=true;});});
  let code;p.onExit(e=>{code=e.exitCode;exited=true;closed=pending===0;});
  const wait=async(cond,ms=3000)=>{const t=performance.now();while(!cond(snap)&&!closed&&performance.now()-t<ms)await sleep(4);return cond(snap);};
  return {p,term,cols,events,wait,line,begin,get raw(){return raw;},get screen(){return snap;},get closed(){return closed;},get code(){return code;},
    async quit(){
      if(!exited)p.write('\x04');
      if(await wait(()=>closed,30000))return true;
      p.kill();
      if(!await wait(()=>closed,5000))throw Error('PTY 종료 미확인 · '+cols);
      return false;
    }};
}
