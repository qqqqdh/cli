import {execFile} from 'node:child_process';
import {promisify,stripVTControlCharacters as clean} from 'node:util';
import path from 'node:path';
import fs from 'node:fs';
import {mask,restrictTool} from './guard.js';
const exec=promisify(execFile);

export async function checkFile(cwd,file,signal){
  restrictTool(cwd,'read_file',{path:file});
  if(!/\.([cm]?js)$/.test(file)||!fs.statSync(path.resolve(cwd,file)).isFile())throw Error('검증할 JS 파일 경로를 입력하세요.');
  file=fs.realpathSync(path.resolve(cwd,file));
  cwd=fs.realpathSync(cwd);
  const env={PATH:process.env.PATH,SystemRoot:process.env.SystemRoot};
  try{
    const {stdout}=await exec(process.execPath,['--permission','--allow-fs-read='+cwd,'--',path.resolve(cwd,file)],
      {cwd,env,signal,timeout:30000,windowsHide:true,maxBuffer:512000});
    return {ok:true,log:clean(stdout).slice(-3000)};
  }catch(e){
    signal.throwIfAborted();
    if(e.killed||e.code!==1)throw e;
    return {ok:false,log:mask(clean(e.stdout+'\n'+e.stderr)).slice(-4000)};
  }
}

export async function verifyLoop(cwd,file,signal,repair,check=checkFile){
  restrictTool(cwd,'read_file',{path:file});
  const original=fs.readFileSync(path.resolve(cwd,file));
  for(let i=0;i<=2;i++){
    restrictTool(cwd,'read_file',{path:file});
    if(!fs.readFileSync(path.resolve(cwd,file)).equals(original))throw Error('검증 파일 변경 감지');
    const result=await check(cwd,file,signal);
    if(result.ok||i===2)return {...result,repairs:i};
    await repair(result.log,i+1);
  }
}
