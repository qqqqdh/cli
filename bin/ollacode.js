#!/usr/bin/env node
// npm needs a portable bin target. Go owns the CLI and its workers.
import {spawn} from 'node:child_process';
import {chmodSync,lstatSync} from 'node:fs';
import {fileURLToPath} from 'node:url';
const win=process.platform==='win32';
const file=fileURLToPath(new URL(`ollacode-native-${process.platform}-${process.arch}${win?'.exe':''}`,import.meta.url));
function fail(error){
  console.error('Ollacode Go 실행 실패 · '+error.message+' · 소스 빌드: npm run build:core');
  process.exitCode=1;
}
try{
  const info=lstatSync(file);
  if(!info.isFile())throw Error('실행 파일이 아닙니다.');
  if(!win && !(info.mode&0o111))chmodSync(file,0o755);
  const child=spawn(file,process.argv.slice(2),{stdio:'inherit'});
  child.once('error',fail);
  // The foreground child already receives keyboard interrupts.
  process.on('SIGINT',()=>{});
  process.on('SIGTERM',()=>child.kill('SIGTERM'));
  child.once('exit',(code,signal)=>{process.exitCode=code??(signal==='SIGINT'?130:143);});
}catch(error){fail(error);}
