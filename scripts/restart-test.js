import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {setTimeout as wait} from 'node:timers/promises';
import {fileURLToPath} from 'node:url';

const root=process.env.OLLACODE_RECOVERY_FIXTURE;
if(root){
  const {serve}=await import('../src/service.js');
  await serve(root,{},async(_,__,opt)=>{
    opt.report('abababab-123 · fixture');
    process.send('dispatched');
    await wait(30000);
  });
}else{
  const dir=fs.mkdtempSync(path.join(os.tmpdir(),'olla-interrupt-'));
  process.env.HOME=process.env.USERPROFILE=dir;
  const {service,serve,tasks}=await import('../src/service.js');
  const id=await service(dir,'submit a | b | c');
  const child=spawn(process.execPath,[fileURLToPath(import.meta.url)],{env:{...process.env,OLLACODE_RECOVERY_FIXTURE:dir},stdio:['ignore','inherit','inherit','ipc'],windowsHide:true});
  try{
    const [event]=await once(child,'message',{signal:AbortSignal.timeout(30000)});
    assert.equal(event,'dispatched');
    const exit=once(child,'exit');
    child.kill('SIGKILL');
    await exit;
    await wait(2100);
    assert.equal(tasks(dir)[0].state,'중단');
    let reruns=0;
    await serve(dir,{},async()=>{reruns++;},300);
    assert.equal(reruns,0);
    assert.match(await service(dir,'show '+id),/팀|team show/);
    console.log('PASS · forced worker exit, restart, retained team, no repeated edit');
  }finally{
    if(child.exitCode===null&&!child.killed)child.kill();
    fs.rmSync(dir,{recursive:true,force:true});
  }
}
