// Saturate logical CPUs only during the paste. Keep the test bounded on shared runners.
import assert from 'node:assert/strict';
import os from 'node:os';
import {Worker} from 'node:worker_threads';
import {once} from 'node:events';
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

const cli=process.argv.includes('--cli');
const home=fs.mkdtempSync(path.join(os.tmpdir(),'paste-'));
const received=[];
const server=http.createServer(async(req,res)=>{
  if(req.url!=='/api/chat'){res.writeHead(404).end();return;}
  let raw='';req.setEncoding('utf8');
  for await(const chunk of req)raw+=chunk;
  received.push(JSON.parse(raw).messages.findLast(m=>m.role==='user')?.content);
  res.end(JSON.stringify({message:{role:'assistant',content:'QA_ACCEPTED'},done:true})+'\n');
});

const count=os.availableParallelism();
const paste='가나다라마바사아자차\n'.repeat(1000)+'끝문장';
const workers=[];
try{
  if(cli){
    process.env.HOME=process.env.USERPROFILE=home;
    process.env.OLLACODE_UI_EXE=fileURLToPath(new URL('../bin/ollacode.exe',import.meta.url));
    server.listen(0,'127.0.0.1');await once(server,'listening');
    fs.mkdirSync(path.join(home,'.ollacode'));
    fs.writeFileSync(path.join(home,'.ollacode','config.json'),JSON.stringify({
      ollamaHost:'http://127.0.0.1:'+server.address().port,model:'fixture'
    }));
  }
  const {open,sleep}=await import('./terminal.mjs');
  const {ready}=await import('./scenario.mjs');
  for(const cols of [60,100,156]){
    const r=open({cols,rows:30,cwd:home});
    try{
      if(cli)assert.ok(await r.wait(s=>s.includes('Ctrl+D'),45000),'chat startup');
      else await ready(r);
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
      assert.ok(await r.wait(s=>s.includes(cli?'끝문장│':'끝문장▏'),5000),cols+' long paste timeout');
      console.log(cols+' columns · '+count+' workers · '+paste.length+' chars · '+Math.round(performance.now()-start)+' ms');
      if(cli){
        r.p.write('\r');
        assert.ok(await r.wait(s=>s.includes('QA_ACCEPTED'),20000),'no chat response');
        assert.ok(received.length===1&&received.shift()===paste,'pasted message changed');
      }
    }finally{
      await Promise.all(workers.splice(0).map(w=>w.terminate()));
      assert.ok(await r.quit()&&r.code===0);
    }
  }
}catch(e){console.error(e);process.exitCode=1;}finally{
  server.close();
  fs.rmSync(home,{recursive:true,force:true,maxRetries:5});
  process.exit();
}
