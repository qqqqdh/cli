import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import {execFile} from 'node:child_process';
import {promisify,stripVTControlCharacters as clean} from 'node:util';
import {randomUUID} from 'node:crypto';
import {mask,restrictTool} from './guard.js';
const exec=promisify(execFile);
export const image='node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202';

export function dockerArgs(dir,relative,name){
  if(dir.includes(','))throw Error('임시 경로에 쉼표를 사용할 수 없습니다.');
  return ['run','--rm','--name',name,'--pull=never','--network=none','--read-only','--user=65534:65534',
    '--cap-drop=ALL','--security-opt=no-new-privileges','--pids-limit=64','--cpus=1','--memory=384m',
    '--mount','type=bind,src='+dir+',dst=/project,readonly','--workdir=/project','--tmpfs=/tmp:rw,noexec,nosuid,size=32m',
    image,'node','--','/project/'+relative];
}
export async function isolated(cwd,file,signal){
  cwd=fs.realpathSync(cwd);
  restrictTool(cwd,'read_file',{path:file});
  const relative=path.relative(cwd,path.resolve(cwd,file)).split(path.sep).join('/');
  if(!/\.[cm]?js$/.test(relative))throw Error('isolate <추적 중인 JS 파일>');
  const opts={cwd,signal,timeout:30000,windowsHide:true,maxBuffer:8*1024*1024};
  const listing=await exec('git',['ls-files','--cached','-z'],opts);
  const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-iso-'));
  const name='ollacode-'+randomUUID();
  let size=0;
  try{
    fs.chmodSync(tmp,0o755);
    for(const f of listing.stdout.split('\0')){
      if(!f||f.split('/').some(p=>p.startsWith('.')||/^(node_modules|credentials|secrets?|id_rsa|id_ed25519)(\.|$)|\.(pem|key|pfx|p12|kdbx)$/i.test(p)))continue;
      restrictTool(cwd,'read_file',{path:f});
      const src=path.join(cwd,f),dest=path.join(tmp,f);
      const stat=fs.lstatSync(src,{throwIfNoEntry:false});
      if(!stat?.isFile())continue;
      if((size+=stat.size)>256*1024*1024)throw Error('격리 스냅샷이 256 MiB를 초과합니다.');
      fs.mkdirSync(path.dirname(dest),{recursive:true});
      fs.copyFileSync(src,dest,fs.constants.COPYFILE_EXCL);fs.chmodSync(dest,0o444);
    }
    if(!fs.existsSync(path.join(tmp,relative)))throw Error('검증 파일을 먼저 Git에 추가하세요.');
    const args=dockerArgs(tmp,relative,name);
    try{
      const result=await exec('docker',args,{...opts,timeout:60000,maxBuffer:1024*1024});
      return {ok:true,log:clean(mask(result.stdout)).slice(-4000)};
    }catch(e){
      if(e.killed||signal?.aborted||e.code==='ERR_CHILD_PROCESS_STDIO_MAXBUFFER')
        await exec('docker',['rm','-f',name],{windowsHide:true,timeout:5000}).catch(()=>{});
      signal?.throwIfAborted();
      if(e.code===1&&!e.killed)return {ok:false,log:clean(mask(e.stdout+'\n'+e.stderr)).slice(-4000)};
      throw Error('Docker 실행 불가 · 호스트에서 대신 실행하지 않습니다. docker pull '+image+' 및 Docker 상태를 확인하세요.');
    }
  }finally{fs.rmSync(tmp,{recursive:true,force:true});}
}
