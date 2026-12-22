import fs from 'node:fs';
import path from 'node:path';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {storage} from './trust.js';
import {fitWidth,strWidth,cyan,gray} from './ui.js';
import {modelBar} from './terminal.js';
const exec=promisify(execFile);
export const modes=['일반','설계','편집','협업'];
export function dock(cwd,config,width,mode){
  const name=path.basename(cwd).replace(/[\x00-\x1f\x7f]/g,'');
  let top=cyan('  '+mode)+'  '+fitWidth(name,Math.max(4,Math.min(25,width-18)))+gray('   F1 홈');
  for(const link of ({일반:['/model','/resume'],설계:['/window','/mode'],편집:['/changes','/rewind'],협업:['/dashboard','/team']})[mode]??[]){
    if(strWidth(top)+link.length+3>width)break;
    top+=gray('   '+link);
  }
  const lines=[fitWidth(top,width)];
  if(mode!=='협업')lines.push(...modelBar(config,width));
  return lines;
}
export async function prepare(root,editor){
  const git=(...args)=>exec('git',args,{cwd:root,windowsHide:true,timeout:12000});
  let head=false;
  try{await git('rev-parse','--verify','HEAD');head=true;}catch(e){if(e.code==='ENOENT')throw Error('Git 설치가 필요합니다.');}
  if(head){
    if((await git('rev-parse','--show-prefix')).stdout.trim())throw Error('저장소 최상위 폴더에서 /team 을 실행하세요.');
    const status=(await git('status','--porcelain','-uall')).stdout.trimEnd();
    if(status){
      await editor.viewLines('협업 준비 · 먼저 변경을 커밋하거나 별도로 보관하세요',status.split(/\r?\n/).map(x=>x.replace(/[\x00-\x1f\x7f]/g,'')));
      throw Error('작업 폴더를 그대로 유지했습니다. /git 확인 후 /team 으로 다시 시작하세요.');
    }
    return;
  }
  if(fs.readdirSync(root).some(f=>f!=='.git'))throw Error('협업 전 Git 첫 커밋이 필요합니다. 포함할 파일을 직접 확인하세요.');
  if(await editor.select('빈 폴더에 Git과 빈 첫 커밋을 만들까요?',[{label:'취소'},{label:'이 폴더만 초기화 · 파일 추가 없음'}])!==1)throw Error('초기화 취소');
  if(!fs.existsSync(path.join(root,'.git')))await git('init');
  if((await git('rev-parse','--show-prefix')).stdout.trim()||(await git('ls-files')).stdout.trim())throw Error('기존 저장소 확인 필요');
  await git('-c','user.name=Ollacode','-c','user.email=local@localhost','commit','--allow-empty','-m','Initialize empty workspace');
}
export function actions(id,t){
  const entries=[['작업 보기','show '+id]];
  if(t.status==='중단'){
    for(const [role,w] of Object.entries(t.workers||{}))if(w.error){
      entries.push([role+' 재시도','retry '+id+' '+role]);
      for(const p of ['claude','codex','antigravity'])if(p!==role)
        entries.push([role+' → '+p+' 재배정','reassign '+id+' '+role+' '+p+' Complete the original assignment.']);
    }
  }
  if(t.status==='충돌 또는 통합 실패')entries.push(['충돌 해결 후 통합','finish '+id]);
  if(['중단','수동 검토','적용 대기'].includes(t.status))entries.push(['통합 검토','review '+id]);
  if(['수동 검토','적용 대기'].includes(t.status))entries.push(['파일 선택','apply '+id+' --pick'],['전체 검토 및 적용','apply '+id]);
  return entries.map(([label,value])=>({label,value}));
}
export async function recovery(root,editor,known){
  const dir=storage(root,'teams');
  const list=[];
  if(fs.existsSync(dir))for(const id of fs.readdirSync(dir)){
    if(!/^[a-f0-9]{8}-[a-f0-9]{3}$/.test(id)||known&&id!==known)continue;
    const f=path.join(dir,id,'state.json');
    if(!fs.existsSync(f))continue;
    let t;try{t=JSON.parse(fs.readFileSync(f,'utf8'));if(!t?.status)continue;}catch{continue;}
    list.push({label:id+' · '+t.status,hint:t.goal||t.tasks?.[0],mtime:fs.statSync(f).mtimeMs,id,t});
  }
  if(!list.length)throw Error('작업 없음');
  list.sort((a,b)=>b.mtime-a.mtime);
  const item=list[known?0:await editor.select('최근 작업',list)];
  if(!item)return;
  const options=actions(item.id,item.t);
  return options[await editor.select(item.label,options)]?.value;
}
export async function authStatus(provider,signal){
  const {executable}=await import('./providers.js');
  let command;
  try {command=executable(provider);}catch{return '설치 확인 필요';}
  try{
    const [bin,...args]=command;
    const flags={codex:['login','status'],claude:['auth','status','--json'],antigravity:['usage','--json']}[provider];
    const {stdout,stderr}=await exec(bin,[...args,...flags],{cwd:process.env.SystemRoot||path.dirname(process.execPath),windowsHide:true,timeout:15000,signal});
    if(provider==='claude')return JSON.parse(stdout).loggedIn?'로그인됨':'로그인 필요';
    if(/not logged in|login required|please sign in/i.test(stdout+stderr))return '로그인 필요';
    if(provider==='codex')return /logged in/i.test(stdout+stderr)?'로그인됨':'설치됨 · 인증 미확인';
    const result=JSON.parse(stdout);
    return result.status==='SUCCESS' && /quota|usage|%|reset/i.test(result.response)?'로그인됨':'설치됨 · 인증 미확인';
  }catch(e){
    if(e.code==='ENOENT')return '미설치';
    if(/not logged in|login required|please sign in|"loggedIn"\s*:\s*false/i.test(String(e.stdout)+e.stderr))return '로그인 필요';
    return '설치됨 · 인증 미확인';
  }
}
