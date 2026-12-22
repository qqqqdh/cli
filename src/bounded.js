import fs from 'node:fs/promises';
import {spawn,execFile} from 'node:child_process';
import path from 'node:path';
export async function readText(file){
  const fd=await fs.open(file,'r');
  try{
    const stat=await fd.stat();
    if(!stat.isFile()||stat.nlink!==1||stat.size>4194304)throw Error('4 MiB 이하 일반 텍스트 파일만 허용됩니다.');
    const buf=Buffer.alloc(stat.size+1);
    const {bytesRead}=await fd.read(buf,0,buf.length,0);
    if(bytesRead!==stat.size||buf.subarray(0,bytesRead).includes(0))throw Error('바이너리 또는 변경 중인 파일');
    return new TextDecoder('utf8',{fatal:true,ignoreBOM:true}).decode(buf.subarray(0,bytesRead));
  }finally{await fd.close();}
}
export function shell(cmd,args,ctx,timeout){
  ctx.signal?.throwIfAborted();
  const windows=process.platform==='win32';
  return new Promise((resolve,reject)=>{
    const child=spawn(cmd,args,{cwd:ctx.cwd,windowsHide:true,detached:!windows,stdio:['ignore','pipe','pipe']});
    const chunks=[];
    let remaining=262144,trimmed=false,reason='';
    function capture(chunk){
      if(chunk.length>remaining)trimmed=true;
      if(remaining>0)chunks.push(chunk.subarray(0,remaining));
      remaining=Math.max(0,remaining-chunk.length);
    }
    child.stdout.on('data',capture);
    child.stderr.on('data',capture);
    const stop=msg=>{
      if(reason||!child.pid)return;
      reason=msg;
      const finish=()=>{child.kill('SIGKILL');child.stdout.destroy();child.stderr.destroy();};
      if(windows)execFile(path.join(process.env.SystemRoot,'System32','taskkill.exe'),['/T','/F','/PID',String(child.pid)],{windowsHide:true,timeout:2000},finish);
      else {try{process.kill(-child.pid,'SIGKILL');}catch{finish();}}
    };
    const timer=setTimeout(()=>stop('timeout'),Math.max(100,Math.min(600000,Number(timeout)||120000)));
    const abort=()=>stop('cancelled');
    ctx.signal?.addEventListener('abort',abort,{once:true});
    child.on('error',reject);
    child.on('close',code=>{
      clearTimeout(timer);ctx.signal?.removeEventListener('abort',abort);
      resolve({text:(Buffer.concat(chunks).toString().trim()||'(no output)')+(trimmed?'\n[output truncated 256 KiB]':'')+'\n['+(reason||'exit code '+code)+']',isError:!!reason||code!==0});
    });
  });
}
