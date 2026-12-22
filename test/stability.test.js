import test from 'node:test';
import assert from 'node:assert/strict';
import os from 'node:os';
import fs from 'node:fs';
import path from 'node:path';
import {cleanEnv} from '../src/permissions.js';
import {messageFor} from '../src/terminal.js';
import {image} from '../src/isolate.js';
import {readText} from '../src/bounded.js';
import {mask} from '../src/guard.js';
import {archiveOlder} from '../src/privacy.js';
import {missingFlags} from '../src/runtime.js';
import {profile,role,windowSize} from '../src/profiles.js';
test('16 isolate probe env, mask known secrets, use immutable test image',()=>{
 process.env.QA_PROBE_KEY='fake';
 assert.equal(cleanEnv('tmp').QA_PROBE_KEY,undefined);
 delete process.env.QA_PROBE_KEY;
 assert.doesNotMatch(mask('postgres://admin:fake@host/db xoxb-fake-token'),/fake/);
 assert.match(image,/@sha256:[a-f0-9]{64}$/);
});
test('16 show distinct offline, quota, auth and version remedies',()=>{
 assert.match(messageFor(Error('401 unauthorized'),'claude'),/claude auth login/);
 assert.match(messageFor(Error('429 rate limit'),'codex'),/한도/);
 assert.match(messageFor(Error('ENETUNREACH'),'codex'),/네트워크/);
 assert.deepEqual(missingFlags('codex','--json --sandbox --ephemeral'),['--model']);
});
test('16 binary and size guards',async t=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'text-'));
 t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
 const f=path.join(dir,'file');fs.writeFileSync(f,'a\0b');
 await assert.rejects(readText(f),/바이너리/);
 fs.writeFileSync(f,Buffer.alloc(4194305));
 await assert.rejects(readText(f),/4 MiB/);
});
test('16 active session cap keeps original bytes in archive',t=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'archive-'));
 t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
 for(let i=0;i<33;i++)fs.writeFileSync(path.join(dir,String(i).padStart(8,'0')+'.json'),'example');
 archiveOlder(dir);
 assert.equal(fs.readdirSync(dir).filter(n=>n.endsWith('.json')).length,30);
 assert.equal(fs.readdirSync(path.join(dir,'archive')).length,3);
});
test('16 role and window controls are per model',()=>{
 const a={config:{},model:'codex/unit',estimateTokens:()=>20,numCtx:4096};
 windowSize(a,'4096');role(a.config,'claude CSS');
 assert.equal(a.config.modelWindows[a.model],4096);
 assert.equal(a.config.teamRoles.claude,'CSS');
 assert.throws(()=>windowSize(a,'-100'));
});

test('16 local HTTP stream handles disconnect, expired login, quota and final unterminated line',async t=>{
 const {createServer}=await import('node:http');
 const {chatStream}=await import('../src/ollama.js');
 const server=createServer((req,res)=>{
   const scenario=req.url.split('/')[1];
   if(scenario==='reset')return req.socket.destroy();
   if(scenario==='partial')return res.end('{"message":{"content":"half"}}\n');
   if(scenario==='ok')return res.end('{"message":{"content":"ok"},"done":true}');
   res.writeHead(Number(scenario));res.end('{"error":"test"}');
 });
 await new Promise(r=>server.listen(0,'127.0.0.1',r));
 t.after(()=>{server.closeAllConnections();server.close();});
 const ask=async scenario=>{
   let output='';
   for await(const row of chatStream({host:'http://127.0.0.1:'+server.address().port+'/'+scenario,model:'test',messages:[]}))output+=row.message.content;
   return output;
 };
 await assert.rejects(ask('reset'),/연결/);
 await assert.rejects(ask('partial'),/retry/);
 for(const code of [401,429])await assert.rejects(ask(String(code)),e=>e.status===code);
 assert.equal(await ask('ok'),'ok');
});
