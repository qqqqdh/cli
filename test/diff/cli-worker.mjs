// 고정한 외부 CLI 출력을 한 소스 트리의 provider 코드에 통과시킵니다.
import fs from 'node:fs';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const [root,file]=process.argv.slice(2);
const {cliChat}=await import(pathToFileURL(path.join(root,'src','providers.js')).href);
const out=[];
for(const c of JSON.parse(fs.readFileSync(file,'utf8'))){
  process.env.FAKE_CASE=JSON.stringify(c);
  const r={name:c.name,chunks:[]};
  try{
    const signal=c.cancel?AbortSignal.timeout(700):undefined;
    for await(const m of cliChat(c.provider,{messages:[{role:'user',content:'안녕'}],tools:[{function:{name:'read_file'}}],signal},process.cwd()))r.chunks.push(m);
  }catch(e){r.error=[e.name,e.message];}
  out.push(r);
}
fs.writeFileSync('result.json',JSON.stringify(out));
process.exit(0);
