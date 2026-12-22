// Replays fixed Ollama answers through `ollacode -p` and records output and request history.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import {listen} from './listen.mjs';
const cases=JSON.parse(fs.readFileSync(new URL('./ollama-fixtures.json',import.meta.url),'utf8'));
export async function chat(run,box){
  const results=[];
  for(const c of cases){
    const seen=[];let turn=0;
    const server=http.createServer(async(q,r)=>{
      let b='';for await(const x of q)b+=x;
      if(q.url==='/api/show')return r.end(JSON.stringify({capabilities:['completion','tools','thinking'],model_info:{}}));
      if(q.url==='/api/tags')return r.end(JSON.stringify({models:[{name:'mock:1'}]}));
      if(q.url!=='/api/chat'){r.statusCode=404;return r.end('{}');}
      const body=JSON.parse(b);
      if(!body.messages?.length)return r.end('{"done":true}\n'); // warm-up
      seen.push({messages:body.messages.filter(m=>m.role!=='system'),tools:(body.tools??[]).map(t=>t.function.name)});
      const t=c.turns[Math.min(turn++,c.turns.length-1)];
      if(t.status){r.statusCode=t.status;return r.end(JSON.stringify(t.body));}
      for(const m of t)r.write(JSON.stringify({...m,done:false})+'\n');
      r.end(JSON.stringify({message:{role:'assistant',content:''},done:true,prompt_eval_count:10,eval_count:5})+'\n');
    });
    const b=box(),host=await listen(server);
    fs.writeFileSync(path.join(b.cwd,'a.txt'),'한글\r\n둘째');
    fs.mkdirSync(path.join(b.home,'.ollacode'));
    fs.writeFileSync(path.join(b.home,'.ollacode','config.json'),JSON.stringify({ollamaHost:host,model:'mock:1',showStats:false}));
    const {code,out,err}=await run({...b,args:['--no-mcp','-p',c.prompt]});
    server.closeAllConnections();server.close();
    const clean=s=>s.replaceAll(JSON.stringify(b.cwd).slice(1,-1),'<CWD>').replaceAll(b.cwd,'<CWD>').replaceAll(host,'<HOST>');
    results.push({name:c.name,code,out:clean(out),err:clean(err),seen:JSON.parse(clean(JSON.stringify(seen)))});
  }
  return results;
}
