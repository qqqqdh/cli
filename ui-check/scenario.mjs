// 1~41: the UI lab replay, unchanged in input and expectation. The rest is new in stage 0.6.
import fs from 'node:fs';
import path from 'node:path';
import {open,sleep} from './terminal.mjs';
export function readTrace(f){
  const raw=fs.readFileSync(f,'utf8');
  if(!raw.endsWith('\n'))throw Error('UI 기록 쓰기 미완료 · '+path.basename(f)+' · '+raw.length);
  return raw.trimEnd().split('\n').map(l=>JSON.parse(l));
}
export async function ready(r){
  if(!await r.wait(s=>s.includes('UI LAB')&&s.includes('대기 0'),45000))throw Error(r.cols+' 시작 실패 · '+r.screen);
  // Some ConPTY sessions already show a y before the first key is sent.
  if(process.platform==='win32'){
    await sleep(350);
    if(r.screen.includes('❯ y▏')){
      console.warn('ConPTY 초기 입력 y · Ctrl+U',r.cols);
      r.p.write('\x15');
    }
  }
  if(!await r.wait(s=>s.includes('❯ ▏'),6000))throw Error(r.cols+' 초기 입력창 오류 · '+r.screen);
}
export async function functional(cols,rows,dir){
  const trace=path.join(dir,`trace-${cols}.jsonl`),r=open({cols,rows,cwd:dir,trace}),checks={},scenes={},failed=[];
  const check=(name,ok)=>{checks[name]=!!ok;if(!ok)failed.push(cols+' '+name+'\n'+r.screen);};
  const act=async(key,expect,name,ms=15000)=>{if(key)r.p.write(key);
    const ok=await r.wait(s=>typeof expect==='function'?expect(s):s.includes(expect),ms);
    if(!ok)throw Error(cols+' '+name+' · '+r.screen);
    if(!/진행 \d\d\/50/.test(r.screen))await sleep(65);
    check(name,ok);scenes[name]=r.screen;};
  const cmd=async(t,expect,name)=>{r.p.write(t);if(!await r.wait(s=>s.includes('❯ '+t+'▏'),15000))throw Error('입력 미반영 · '+t+' · '+r.screen);await act('\r',expect,name,30000);};
  let old;
  try{
    await ready(r);check('start',r.screen.includes('UI LAB')&&r.screen.includes('대기 0')&&r.screen.includes('❯ ▏'));scenes.start=r.screen;
    await cmd('/model','모델 선택 · ↑↓','model');
    await act('\x1b[B','› Claude','modelMove');
    await act('\r','● Claude','modelChange');
    await cmd('/edit','파일 편집 승인','ask');
    check('singleApproval',r.screen.split('파일 편집 승인').length===2);
    const color=(y,x)=>r.line(y)?.getCell(x)?.getFgColor();
    check('diffColors',color(4,2)===1&&color(5,2)===2);
    await act('y',s=>s.includes('승인 완료')&&!s.includes('파일 편집 승인'),'allow');
    await cmd('/edit','파일 편집 승인','askAgain');
    await act('n','편집 거절','reject');
    await cmd('/diff','+ return','diff');
    await act('\x1b',s=>!s.includes('+ return'),'closeDiff');
    await cmd('/history','기록 6000','history');
    await act('한글','한글▏','korean');
    await act('\x1b[D','한▏글','left');
    await act('국','한국▏글','insert');
    await act('\x1b[F','한국글▏','end');
    await act('\x1b[200~첫줄\n둘째\x1b[201~','한국글첫줄↵둘째▏','paste');
    await act('\x1b[<64;4;6M',s=>s.includes('기록 5997')&&!s.includes('기록 6000')&&s.includes('한국글첫줄↵둘째▏'),'wheelUp');
    await act('\x1b[<65;4;6M','기록 6000','wheelDown');
    await act('\x1b[5~',s=>!s.includes('기록 6000')&&s.includes('이전 기록'),'page');
    await act('\x1b[F','기록 6000','latest');
    const resize=async(c,h,name)=>{r.term.resize(c,h);r.p.resize(c,h);await sleep(350);
      await act('',s=>s.includes('─'.repeat(c-1))&&s.split('\n')[h-2]?.includes('대기 0')&&s.includes('한국글첫줄↵둘째▏'),name);};
    await resize(cols===60?100:60,22,'resize');
    await resize(cols,rows,'restoreSize');
    await act('\x15','❯ ▏','clear');
    await cmd('/team','진행 ','team');
    await act('예약','예약▏','during');
    await act('\r','대기 1','queue');
    await act('\x1b',s=>s.includes('중단됨')&&s.includes('보류 1'),'stop');
    await cmd('/resume','진행 ','resume');
    await act('우선','우선▏','priorityDraft');
    await act('\t',s=>s.includes('❯ 우선')&&s.includes('❯ ▏')&&/진행 \d\d\/50/.test(s),'priority');
    await act('\x1b',s=>s.slice(s.lastIndexOf('❯ 우선')).includes('중단됨')&&!s.includes('진행 ')&&s.includes('매번 확인'),'cancel');
    check('pinned',Object.values(scenes).every(s=>s.split('\n')[0].includes('UI LAB')&&s.match(/Ollacode/g)?.length===1));
    old=Object.keys(checks).length;

    // Real core calls on the same screen.
    await cmd('/read sample.txt',s=>s.includes('1\t한글 본문')||/1 +한글 본문/.test(s),'readReal');
    await cmd('/read control.txt','빨강','readControl');
    check('controlShown',r.screen.includes('�[31m빨강')&&!r.raw.includes('\x1b[31m빨강'));
    await cmd('/read .env','민감한 경로','readDenied');
    await cmd('/read none.txt','ENOENT','readMissing');
    await cmd('/edit','파일 편집 승인','askCancel');
    r.p.write('초안아님');await sleep(80);check('askKeepsFocus',r.screen.includes('파일 편집 승인')&&!r.screen.includes('초안아님'));
    await act('\x1b',s=>s.includes('승인 취소')&&!s.includes('파일 편집 승인'),'cancelApproval');
    await act('y','❯ y▏','lateYesIsText');
    await act('\x15','❯ ▏','clearLate');
    await cmd('/edit','파일 편집 승인','askResize');
    const approvedSize=(s,w,h)=>s.split('\n').length===h&&s.split('\n').some(l=>l.trimEnd()==='─'.repeat(w-1))&&s.split('파일 편집 승인').length===2;
    r.term.resize(90,26);r.p.resize(90,26);await act('',s=>approvedSize(s,90,26),'approvalSurvivesResize');
    r.term.resize(cols,rows);r.p.resize(cols,rows);if(!await r.wait(s=>approvedSize(s,cols,rows),15000))throw Error(cols+' 승인 창 복구 실패');
    r.p.write('yy');await act('','승인 완료','doubleYes');
    await act('\x15','❯ ▏','clearDouble');
    const long='가나다라마바사아자차\n'.repeat(1000)+'끝문장';
    await act('\x1b[200~'+long+'\x1b[201~','끝문장▏','longPaste',30000);
    await act('\r',s=>s.includes('진행 ')&&s.includes('❯ ▏'),'longSubmit');
    await act('\x1b',s=>s.includes('중단됨')&&!s.includes('진행 '),'longCancel');
  }finally{check('exit',await r.quit()&&r.code===0&&r.raw.includes('\x1b[?1049l'));}
  if(!checks.exit)throw Error(cols+' PTY 종료 실패 · '+r.code+' · '+failed.join('\n'));
  check('normalBuffer',r.term.buffer.active.type==='normal');
  const t=readTrace(trace),core=t.filter(e=>e.kind==='core'),by=(l,k)=>Map.groupBy(l,e=>e[k]);
  const probes=t.filter(e=>e.kind==='emit'&&e.type==='confirm').length;
  check('oneEndPerRun',[...by(core.filter(e=>e.type==='tool:end'),'runId').values()].every(l=>l.length===1));
  const approved=new Set(t.filter(e=>e.kind==='emit'&&e.type==='confirm').map(e=>e.runId));
  const ends=core.filter(e=>e.type==='tool:end'&&approved.has(e.runId)).map(e=>e.state);
  // allow, deny, cancel, allow: exactly two executions for four questions.
  check('approvalsRunOnce',probes===4&&ends.filter(s=>s==='success').length===2&&ends.includes('cancelled')&&ends.includes('error'));
  const emit=t.filter(e=>e.kind==='emit').length,apply=t.filter(e=>e.kind==='apply').length;
  check('noLostEvents',emit===apply);
  return {cols,checks,old,scenes,failed,emit,apply};
}
// Uses the arrival time of the output, not the polling timer (15.6 ms on Windows).
// Expects the whole draft so far, so a key that is really lost fails every later one too.
async function key(r,typed){
  const c=typed.at(-1),want='❯ '+typed+'▏',from=r.events.length,t=performance.now();
  r.p.write(c);await r.wait(s=>s.includes(want),6000);
  const hit=r.events.slice(from).find(e=>e.snap.includes(want));if(!hit)console.log('KEY',r.cols,JSON.stringify(typed),r.screen.split('\n').at(-3),r.closed);return hit?hit.at-t:null;
}
export async function streams(cols,rows,dir,times=3){
  const trace=path.join(dir,`stream-${cols}.jsonl`),r=open({cols,rows,cwd:dir,trace}),out=[];
  let clean,completed='';
  try{
    await ready(r);
    for(const [input,expected] of [['/model','❯ /model▏'],['\r','모델 선택 ·'],['\x1b[B','› Claude'],['\r','● Claude']]){
      r.p.write(input);
      if(!await r.wait(s=>s.includes(expected),15000))throw Error(cols+' 모델 선택 실패 · '+r.screen);
    }
    for(let i=0;i<times;i++){
      const from=r.events.length,at=r.raw.length,keys=[];
      r.p.write('/stream');
      if(!await r.wait(s=>s.includes('❯ /stream▏'),15000))throw Error(cols+' /stream 입력 미반영 · '+r.screen);
      r.p.write('\r');const started=await r.wait(s=>/진행 \d\d\/50/.test(s),6000);
      for(let n=1;n<=8;n++){keys.push(await key(r,'ab한글x다라마'.slice(0,n)));await sleep(60);}
      const done=await r.wait(s=>s.includes('재생 완료')&&s.includes('작업 완료')&&!/진행 \d\d\/50/.test(s),15000);await sleep(80);
      const ev=r.events.slice(from),seen=new Map();
      for(const {snap,at} of ev){const m=/진행 (\d+)\/50/.exec(snap);if(m&&!seen.has(m[1]))seen.set(m[1],at);}
      const ts=[...seen.values()];
      out.push({cols,started,done,badFrames:ev.filter(e=>!e.snap.includes('UI LAB')).map(e=>[Math.round(e.at-ev[0].at),e.snap.slice(0,120)]),last:done?'':r.screen,seen:seen.size,keys,gaps:ts.slice(1).map((t,j)=>t-ts[j]),lostHeader:ev.filter(e=>!e.snap.includes('UI LAB')).length,
        clears:(r.raw.slice(at).match(/\x1b\[[23]J/g)??[]).length});
      r.p.write('\x15');if(!await r.wait(s=>s.includes('❯ ▏'),6000))throw Error('입력 초기화 실패 · '+cols);
      const idle=[];for(let n=1;n<=8;n++){idle.push(await key(r,'ab한글x다라마'.slice(0,n)));await sleep(60);}
      out.at(-1).idle=idle;r.p.write('\x15');if(!await r.wait(s=>s.includes('❯ ▏'),6000))throw Error('입력 초기화 실패 · '+cols);completed=r.screen;
    }
  }finally{clean=await r.quit();}
  if(!clean||r.code!==0)throw Error(cols+' 스트림 종료 실패 · '+r.code);
  const t=readTrace(trace);
  const runs=[...Map.groupBy(t.filter(e=>e.type==='text'||e.kind==='view'),e=>e.runId)].map(([,l])=>{
    const steps=k=>new Set(l.filter(e=>e.kind===k&&e.step>0).map(e=>e.step)).size;
    const e=new Map(l.filter(x=>x.kind==='emit').map(x=>[x.seq,x.us]));
    return {emit:steps('emit'),apply:steps('apply'),view:steps('view'),lagMs:Math.max(...l.filter(x=>x.kind==='apply').map(x=>(x.us-e.get(x.seq))/1000))};});
  out.forEach((o,i)=>Object.assign(o,runs[i],{clean}));
  out[0].completed=completed;
  return out;
}
