// Saturate logical CPUs only during the paste. Keep the test bounded on shared runners.
import assert from 'node:assert/strict';
import os from 'node:os';
import {Worker} from 'node:worker_threads';
import {once} from 'node:events';
import {open,sleep} from './terminal.mjs';
import {ready} from './scenario.mjs';

const count=os.availableParallelism();
const paste='가나다라마바사아자차\n'.repeat(1000)+'끝문장';
const workers=[];
try{
  for(const cols of [60,100,156]){
    const r=open({cols,rows:30});
    try{
      await ready(r);
      const active=Array.from({length:count},()=>{
        const w=new Worker(`
          const {parentPort}=require('node:worker_threads');
          parentPort.postMessage(true);
          const end=Date.now()+15000;
          while(Date.now()<end){}
        `,{eval:true});
        workers.push(w);
        return once(w,'message');
      });
      await Promise.all(active);
      await sleep(250);
      const start=performance.now();
      r.p.write('\x1b[200~'+paste+'\x1b[201~');
      assert.ok(await r.wait(s=>s.includes('끝문장▏'),5000),cols+' long paste timeout');
      console.log(cols+' columns · '+count+' workers · '+paste.length+' chars · '+Math.round(performance.now()-start)+' ms');
    }finally{
      await Promise.all(workers.splice(0).map(w=>w.terminate()));
      assert.ok(await r.quit()&&r.code===0);
    }
  }
}catch(e){console.error(e);process.exitCode=1;}finally{process.exit();}
