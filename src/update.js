import fs from 'node:fs';
import {cleanEnv} from './permissions.js';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath,pathToFileURL} from 'node:url';
import {execFileSync} from 'node:child_process';
import {createHash,createPublicKey,verify,randomUUID} from 'node:crypto';

const root=path.join(os.homedir(),'.ollacode','updates');
const file=path.join(root,'state.json');
const base=fileURLToPath(new URL('../',import.meta.url));
const version=dir=>JSON.parse(fs.readFileSync(path.join(dir,'package.json'),'utf8')).version;
const digest=buf=>createHash('sha256').update(buf).digest('hex');
const valid=v=>/^\d{1,6}\.\d{1,6}\.\d{1,6}$/.test(v);
const read=()=>fs.existsSync(file)?JSON.parse(fs.readFileSync(file,'utf8')):{};
function store(s){
  const tmp=file+'.'+randomUUID();
  fs.writeFileSync(tmp,JSON.stringify(s),{mode:0o600,flag:'wx',flush:true});fs.renameSync(tmp,file);
}
function location(key){
  if(!key)return base;
  if(!/^[a-f0-9-]{36}$/.test(key))throw Error('업데이트 슬롯 오류');
  return path.join(root,key,'node_modules','ollama-agent-cli');
}
function newer(a,b){
  if(!valid(a)||!valid(b))throw Error('버전 형식 오류');
  const v=b.split('.');
  for(const [i,n] of a.split('.').entries())if(+n!==+v[i])return +n>+v[i];
  return false;
}
function npm(){
  const bin=path.dirname(process.execPath);
  for(const f of [path.join(bin,'node_modules/npm/bin/npm-cli.js'),path.join(bin,'../lib/node_modules/npm/bin/npm-cli.js'),path.join(bin,'../share/nodejs/npm/bin/npm-cli.js')])
    if(fs.existsSync(f))return f;
  throw Error('Node 설치 폴더에서 npm을 찾지 못했습니다.');
}
export function authenticate(bytes,hash,key,signature){
  if(!/^[\da-f]{64}$/i.test(hash)||digest(bytes)!==hash.toLowerCase())throw Error('SHA-256 불일치');
  if(!key||!signature)throw Error('배포 공개키와 서명이 필요합니다.');
  if(key){
    const pub=createPublicKey(key);
    if(pub.asymmetricKeyType!=='ed25519'||!verify(null,bytes,pub,Buffer.from(signature,'base64')))throw Error('배포 서명 오류');
  }
}
function install(s,archive,hash,channel){
  const bytes=fs.readFileSync(archive);
  if(channel)authenticate(bytes,hash,s.channel?.key,channel.signature);
  else if(!/^[a-f0-9]{64}$/i.test(hash)||digest(bytes)!==hash.toLowerCase())throw Error('SHA-256 불일치');
  const key=randomUUID(),dir=path.join(root,key);
  fs.mkdirSync(dir,{mode:0o700});
  const tgz=path.join(dir,'bundle.tgz');
  fs.writeFileSync(tgz,bytes,{flag:'wx'});
  try{
    const opts={env:cleanEnv(dir),cwd:dir,windowsHide:true,encoding:'utf8',timeout:150000,stdio:'pipe'};
    execFileSync(process.execPath,[npm(),'install','--prefix',dir,'--ignore-scripts','--no-audit','--no-fund','--prefer-offline',tgz],opts);
    const dest=location(key),v=version(dest);
    if(!valid(v)||channel&&(v!==channel.version||!newer(v,version(location(s.active)))))throw Error('배포 버전 확인 실패');
    const probe=path.join(dest,'bin','ollacode.js');
    const env=cleanEnv(dir);
    for(const [arg,word] of [['--version',v],['collab','duo-mcp']]){
      if(!fs.existsSync(path.join(dest,'src','index.js'))||!execFileSync(process.execPath,[probe,arg],{...opts,env,timeout:20000}).includes(word))throw Error('설치 후 검사 실패');
    }
    store({...s,active:key,previous:s.active||null,checked:Date.now()});
    return '설치 완료 '+v;
  }catch(e){fs.rmSync(dir,{recursive:true,force:true});throw e;}
}
export function update([action='status',arg,hash]=[]){
  fs.mkdirSync(root,{recursive:true,mode:0o700});
  const lock=path.join(root,'update.lock');
  if(fs.existsSync(lock)&&Date.now()-fs.statSync(lock).mtimeMs>300000)fs.rmSync(lock,{force:true});
  fs.writeFileSync(lock,String(process.pid),{flag:'wx'});
  try{
    const s=read();
    if(action==='status')return '현재 '+version(location(s.active))+' · 자동 업데이트 '+(s.channel?.file||'꺼짐');
    if(action==='install'&&arg&&hash)return install(s,path.resolve(arg),hash);
    if(action==='watch'&&arg&&hash){
      const key=fs.readFileSync(hash,'utf8');
      if(!key.trim().startsWith('-----BEGIN PUBLIC KEY-----'))throw Error('공개키 파일만 사용하세요.');
      if(createPublicKey(key).asymmetricKeyType!=='ed25519')throw Error('Ed25519 공개키 필요');
      store({...s,channel:{file:path.resolve(arg),key},checked:0});return '자동 업데이트 설정 완료';
    }
    if(action==='github'){
      if(!arg)return 'GitHub 자동 설치에는 신뢰한 공개키가 필요합니다. update github 공개키.pem';
      const key=fs.readFileSync(arg,'utf8');
      if(!key.trim().startsWith('-----BEGIN PUBLIC KEY-----')||createPublicKey(key).asymmetricKeyType!=='ed25519')throw Error('Ed25519 공개키 필요');
      store({...s,channel:{file:'GitHub qqqqdh/cli',github:true,key},checked:0});
      return 'GitHub 정식 릴리스 채널 설정 완료 · update check로 확인하세요.';
    }
    if(action==='off'){delete s.channel;store(s);return '자동 업데이트 꺼짐';}
    if(action==='check'&&s.channel){
      if(s.channel.github){
        if(!s.channel.key)throw Error('update github 공개키.pem 으로 재설정하세요.');
        const stage=fs.mkdtempSync(path.join(root,'fetch-'));
        try{
          const current=version(location(s.active));
          const helper=fileURLToPath(new URL('./channel.js',import.meta.url));
          const manifest=JSON.parse(execFileSync(process.execPath,[helper,current],{env:cleanEnv(stage),cwd:stage,windowsHide:true,timeout:90000,encoding:'utf8',stdio:'pipe'}));
          if(!newer(manifest.version,current)){store({...s,checked:Date.now()});return '최신 상태';}
          return install(s,path.join(stage,manifest.name),manifest.sha256,manifest);
        }catch(e){store({...s,checked:Date.now()});throw e;}
        finally{fs.rmSync(stage,{recursive:true,force:true});}
      }
      const manifest=JSON.parse(fs.readFileSync(s.channel.file,'utf8'));
      if(!newer(manifest.version,version(location(s.active)))){store({...s,checked:Date.now()});return '최신 상태';}
      return install(s,path.join(path.dirname(s.channel.file),'ollama-agent-cli-'+manifest.version+'.tgz'),manifest.sha256,manifest);
    }
    if(action==='rollback'){
      if(!Object.hasOwn(s,'previous'))throw Error('이전 설치본 없음');
      const v=version(location(s.previous));
      store({active:s.previous,previous:s.active||null});return '복원 완료 '+v+' · 자동 업데이트 꺼짐';
    }
    throw Error('update status | install 파일.tgz SHA256 | rollback | github | watch manifest.json 공개키.pem | check | off');
  }finally{fs.rmSync(lock,{force:true});}
}
export function source(auto){
  try{
    let s=read();
    if(auto&&s.channel&&Date.now()-(s.checked||0)>86400000){
      try{console.error(update(['check']));s=read();}catch(e){console.error('업데이트 보류 · '+e.message.slice(0,160));}
    }
    const dir=location(s.active);
    if(!fs.existsSync(path.join(dir,'src','index.js')))throw Error('설치본 누락');
    return pathToFileURL(path.join(dir,'src')+path.sep);
  }catch(e){console.error(e.message+' · 기본 설치본 사용');return new URL('./',import.meta.url);}
}
