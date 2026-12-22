import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import assert from 'node:assert/strict';
const root=fs.mkdtempSync(path.join(os.tmpdir(),'nav17-'));
process.env.USERPROFILE=process.env.HOME=root;
const {loadConfig}=await import('../src/config.js');
const {McpManager}=await import('../src/mcp.js');
const m=new McpManager();
try {
 for(let i=0;i<2500;i++)fs.writeFileSync(path.join(root,'file'+i+'.go'),'package demo\nconst OtherTarget'+i+'=1\n');
 fs.writeFileSync(path.join(root,'zz.go'),'package demo\nvar Target int\n');
 fs.writeFileSync(path.join(root,'tsconfig.json'),'{}');
 fs.writeFileSync(path.join(root,'a.ts'),'export function triple(x:number){return x*3;}');
 fs.writeFileSync(path.join(root,'b.ts'),"import {triple} from './a';\nconst n = triple(1);\n");
 m.register('code-nav',loadConfig(root).mcpServers['code-nav']);
 await m.ensure('code-nav');
 const start=Date.now();
 const g=await m.call('code-nav','graph_ask',{query:'target',limit:1});
 console.log(Date.now()-start,g.text);
 assert.match(g.text,/zz.go:2  var  Target/);
 const r=await m.call('code-nav','lsp',{operation:'goToDefinition',filePath:'b.ts',line:2,character:13});
 console.log(r.text);assert.match(r.text,/a\.ts/);
 const refs=await m.call('code-nav','lsp',{operation:'findReferences',filePath:'a.ts',line:1,character:18});
 console.log(refs.text);assert.match(refs.text,/b\.ts/);
 console.log('PASS Go 2501 files + TypeScript definition and references');
}finally{await m.closeAll();await fs.promises.rm(root,{recursive:true,force:true,maxRetries:6});}
