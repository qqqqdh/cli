import fs from 'node:fs';
import path from 'node:path';
import {randomBytes,createCipheriv,createDecipheriv} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {CONFIG_DIR} from './config.js';
import {privateDirectory} from './privacy.js';

let cached;
function dpapi(bytes,operation){
  const exe=path.join(process.env.SystemRoot,'System32','WindowsPowerShell','v1.0','powershell.exe');
  const script="$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Security; $data=[Convert]::FromBase64String([Console]::In.ReadToEnd()); [Console]::Write([Convert]::ToBase64String([Security.Cryptography.ProtectedData]::"+operation+"($data,$null,'CurrentUser')))";
  return Buffer.from(execFileSync(exe,['-NoProfile','-NonInteractive','-Command',script],{
    input:bytes.toString('base64'),encoding:'ascii',windowsHide:true,timeout:15000,stdio:'pipe'
  }),'base64');
}
function key(create){
  if(cached)return cached;
  const dir=path.join(CONFIG_DIR,'vault');
  privateDirectory(dir);
  const file=path.join(dir,'v1','session.key');
  const windows=process.platform==='win32';
  if(create&&!fs.existsSync(file)){
    const raw=randomBytes(32);
    const wrapped=windows?dpapi(raw,'Protect'):raw;
    if(!wrapped.length)throw Error('세션 키 보호 실패');
    const stage=fs.mkdtempSync(path.join(dir,'new-'));
    const temp=path.join(stage,'session.key');
    fs.writeFileSync(temp,wrapped,{flag:'wx',mode:0o600,flush:true});
    try{fs.renameSync(stage,path.dirname(file));}catch(e){fs.unlinkSync(temp);fs.rmdirSync(stage);if(!fs.existsSync(file))throw e;}
  }
  if(!fs.lstatSync(file).isFile())throw Error('세션 키 파일 오류');
  const data=fs.readFileSync(file);
  const result=windows?dpapi(data,'Unprotect'):data;
  if(result.length!==32)throw Error('세션 키 읽기 실패');
  return cached=result;
}
export function seal(text,scope){
  const iv=randomBytes(12);
  const cipher=createCipheriv('aes-256-gcm',key(true),iv);
  cipher.setAAD(Buffer.from(scope));
  const body=Buffer.concat([cipher.update(text,'utf8'),cipher.final()]);
  return 'olla1.'+Buffer.concat([iv,cipher.getAuthTag(),body]).toString('base64');
}
export function unseal(text,scope){
  if(!text.startsWith('olla1.'))return text;
  const data=Buffer.from(text.slice(6),'base64');
  const aes=key(false);
  try{
    const cipher=createDecipheriv('aes-256-gcm',aes,data.subarray(0,12));
    cipher.setAAD(Buffer.from(scope));
    cipher.setAuthTag(data.subarray(12,28));
    return Buffer.concat([cipher.update(data.subarray(28)),cipher.final()]).toString('utf8');
  }catch{throw new SyntaxError('세션 무결성 검사 실패');}
}

