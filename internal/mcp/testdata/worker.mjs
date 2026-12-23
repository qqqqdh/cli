// Runs the MCP client of 2.0.22 on the cases of mcp_test.go. HOME is a temporary folder.
import fs from 'node:fs';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const [src,file]=process.argv.slice(2),load=n=>import(pathToFileURL(path.join(src,n)).href);
const c=JSON.parse(fs.readFileSync(file,'utf8'));
const cfg=await load('mcpConfig.js'),{McpManager}=await import('./mcp-2.0.22.mjs');
const attempt=f=>{try{return f();}catch(e){return {error:e.message};}};
const out={};
out.meta=(c.meta??[]).map(([name,def])=>{const m=cfg.serverMeta(name,def);return [m.about,m.triggers];});
out.triggers=(c.triggers??[]).map(([text,words])=>cfg.matchesTriggers(text,words));
out.add=(c.add??[]).map(a=>attempt(()=>cfg.parseAddArgs(a,c.cwd)));
out.presets=Object.keys(cfg.PRESETS).map(n=>cfg.presetDef(n,c.cwd));
if(c.imports)out.imports=attempt(()=>cfg.discoverImports('all',c.cwd));
if(c.servers){
  const m=new McpManager({mcpIdleMinutes:0});
  await m.registerAll(c.servers);
  const show=l=>l.map(x=>[x.server,x.tool.name]);
  const state=()=>({known:m.known().map(([n,s])=>[n,s.tools.map(({name,description,inputSchema,annotations})=>({name,description,inputSchema,annotations}))]),enabled:m.enabled().map(([n])=>n),uncatalogued:m.uncatalogued(),
    relevant:(c.texts??[]).map(t=>m.relevantTo(t)),search:(c.queries??[]).map(([q,server,limit])=>show(m.search(q,{server:server||undefined,limit}))),
    resolve:(c.refs??[]).map(r=>{const x=m.resolve(r);return x?[x.server,x.tool.name]:null;})});
  out.before=state();
  out.connect={};
  for(const n of c.connect??[])out.connect[n]=await m.ensure(n).then(()=>'',e=>e.message);
  out.after=state();
  out.modes=Object.keys(c.servers).map(n=>m.modeOf(n));
  out.direct=show(m.directTools());
  out.calls=[];
  for(const [server,tool,args] of c.calls??[])out.calls.push(await m.call(server,tool,args,new AbortController().signal).then(r=>r,e=>({error:e.message})));
  await m.closeAll();
}
fs.writeFileSync(file+'.out',JSON.stringify(out));
process.exit(0);
