import os from 'node:os';
import path from 'node:path';
import {strWidth,fitWidth,padEnd,stripAnsi} from './ui.js';

export const quickMenu=[
  ['model','모델과 추론 수준 선택'],['resume','이전 대화 이어가기'],
  ['plan','파일을 바꾸지 않고 설계'],['edit','파일 열기'],
  ['changes','최근 편집 비교'],['team','병렬 작업 시작·복구'],
  ['status','현재 환경과 사용량'],['help','분류별 명령 안내']
].map(([name,desc])=>({name,desc}));
const groups=[
  ['대화','start home resume archive transcript rewind fork clear compact export copy image attachments memory retry pending recover exit'],
  ['편집','plan edit changes undo diff git review checkpoint'],
  ['모델','model models mode effort provider auto live window fast think ponytail economy budget'],
  ['협업','team duo trio dashboard collab jobs bg cancel queue profile role service sandbox'],
  ['설정·진단','status accounts find logs progress bind pending recover doctor setup usage permissions config mcp skills tools keys help'],
];

export function commandGuide(commands,width,topic){
  if(topic){
    const name=topic.replace(/^\//,'');
    if(!Object.hasOwn(commands,name))return ['명령을 찾을 수 없습니다. /help 에서 목록을 확인하세요.'];
    const lines=name==='team'
      ? ['/team','병렬 구현','','/team auto 목표','/team start A | B | C','/team list','/team retry ID 모델','/team apply ID --pick']
      : ['/'+name,...commands[name].desc.split(' · ')];
    return lines.flatMap(s=>wrapWords(s,width));
  }
  const rest=new Set(Object.keys(commands)),lines=['세부 사용법  /help team    단축키  /keys'];
  const col=Math.min(16,Math.max(...[...rest].map(s=>strWidth(s)+3)));
  for(const [group,names] of groups){
    const keys=names.split(' ').filter(n=>rest.delete(n));
    if(group==='설정·진단')keys.push(...rest);
    if(!keys.length)continue;
    lines.push('','[ '+group+' ]');
    for(const name of keys){
      const desc=commands[name].desc.split(' · ')[0];
      lines.push(fitWidth(padEnd('/'+name,col)+desc,width));
    }
  }
  return lines.map(s=>fitWidth(s,width));
}

export function compactPath(file,width){
  const home=os.homedir();
  const value=(file===home||file.startsWith(home+path.sep))?'~'+file.slice(home.length):file;
  if(strWidth(value)<=width)return value;
  let tail='';
  for(const c of Array.from(value).reverse()){
    if(strWidth(c+tail)>Math.floor(width*0.65))break;
    tail=c+tail;
  }
  return fitWidth(value,width-strWidth(tail))+tail;
}

export function wrapWords(text,width,indent='  '){
  width=Math.max(8,width);
  const result=[];
  for(const line of String(text).split('\n')){
    if(strWidth(line)<=width){result.push(line);continue;}
    let row='';
    for(const word of stripAnsi(line).trim().split(/\s+/)){
      if(row.trim() && strWidth(row+' '+word)>width){result.push(row);row=indent;}
      if(row.trim())row+=' ';
      const space=width-strWidth(row);
      if(strWidth(word)>space && /[\\/]/.test(word))row+=compactPath(word,space);
      else for(const c of word){
        if(strWidth(row+c)>width){result.push(row);row=indent;}
        row+=c;
      }
    }
    result.push(row);
  }
  return result;
}

export function retryHint(error){
  const msg=error?.message??'';
  if(/ECONN|ENET|EAI_AGAIN|ENOTFOUND|fetch failed|network|timeout|timed out|연결/i.test(msg))return '/status 연결 확인';
  if(/401|authentication|login|logged in|인증/i.test(msg))return '/accounts 로그인 확인';
  if(/model|모델/i.test(msg))return '/model 모델 선택';
  return '/diff 변경 확인';
}
