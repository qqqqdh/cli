import test from 'node:test';
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

test('Go npm entry reads configured Ollama, piped input and an explicitly allowed file',async t=>{
  const cwd=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-entry-'));
  const cli=process.env.OLLACODE_TEST_INSTALLED_BIN||fileURLToPath(new URL('../bin/ollacode.js',import.meta.url));
  const requests=[];
  const server=http.createServer(async(req,res)=>{
    let raw='';for await(const chunk of req)raw+=chunk;
    if(req.url!=='/api/chat'){res.writeHead(404).end();return;}
    const body=JSON.parse(raw);
    requests.push(body);
    const message=body.messages.at(-1).role==='tool'?{content:'완료'}:
      {tool_calls:[{function:{name:'read_file',arguments:{path:'hello.txt'}}}]};
    res.end(JSON.stringify({message,done:true})+'\n');
  });
  t.after(()=>{server.closeAllConnections();server.close();fs.rmSync(cwd,{recursive:true,force:true,maxRetries:5});});
  server.listen(0,'127.0.0.1');await once(server,'listening');
  fs.mkdirSync(path.join(cwd,'.ollacode'));
  fs.writeFileSync(path.join(cwd,'.ollacode','config.json'),JSON.stringify({
    model:'fixture',ollamaHost:'http://127.0.0.1:'+server.address().port,maxTurns:1
  }));
  fs.writeFileSync(path.join(cwd,'hello.txt'),'설치 확인');
  async function run(args,input=''){
    const child=spawn(process.execPath,[cli,'--no-mcp','--file','hello.txt',...args],
      {cwd,env:{...process.env,HOME:cwd,USERPROFILE:cwd},timeout:60000,windowsHide:true});
    let out='',err='';
    child.stdout.setEncoding('utf8').on('data',s=>out+=s);
    child.stderr.setEncoding('utf8').on('data',s=>err+=s);
    child.stdin.end(input);
    const [code]=await once(child,'close');
    return {code,out,err};
  }
  const piped=await run(['--max-turns','2'],'파일 읽기');
  assert.equal(piped.code,0,piped.err);
  assert.equal(piped.out.trim(),'완료');
  assert.equal(requests.length,2);
  assert.equal(requests[0].model,'fixture');
  assert.equal(requests[0].messages.at(-1).content,'파일 읽기');
  assert.match(requests[1].messages.at(-1).content,/1\t설치 확인/);
  const limited=await run(['-p','읽기']);
  assert.equal(limited.code,2,limited.err);
  assert.equal(requests.length,3);
});
