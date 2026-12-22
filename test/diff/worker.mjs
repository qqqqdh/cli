// Runs every scenario against one source tree and prints what a user and a model would see.
// 사용법: node worker.mjs <소스 루트> <시나리오 파일>  (HOME과 cwd는 run.mjs가 격리합니다)
import fs from 'node:fs';
import path from 'node:path';
import {createHash} from 'node:crypto';
import {pathToFileURL} from 'node:url';
const [root,scenarioFile]=process.argv.slice(2);
process.stdout.columns=100;
const load=n=>import(pathToFileURL(path.join(root,'src',n+'.js')).href);
const {scenarios}=await import(pathToFileURL(scenarioFile).href);
const [{Agent},{DEFAULT_CONFIG},{SkillRegistry},{McpManager},{parseToolCall,toolInputError}]=await Promise.all(['agent','config','skills','mcp','toolCalls'].map(load));
const project=process.cwd(),real=process.stdout.write.bind(process.stdout),out=[];
const tree=dir=>Object.fromEntries(fs.readdirSync(dir,{recursive:true}).map(f=>[f.replaceAll('\\','/'),path.join(dir,f)])
  .filter(([,p])=>fs.lstatSync(p).isFile()).map(([f,p])=>[f,createHash('sha256').update(fs.readFileSync(p)).digest('hex')]).sort());
for(const s of scenarios){
  const cwd=path.join(project,'case');
  fs.rmSync(cwd,{recursive:true,force:true});fs.mkdirSync(cwd);
  s.setup?.(cwd);
  const confirms=[],answers=[...(s.answers??[])];
  const config={...structuredClone(DEFAULT_CONFIG),provider:'ollama',permissionMode:s.mode??'ask',mcpServers:{},showStats:false,fast:!!s.fast,restricted:!!s.restricted};
  const agent=new Agent({cwd,config,mcp:new McpManager(config),skills:new SkillRegistry({cwd,externalDirs:[]}),mcpServers:[],
    ui:{async confirm(r){confirms.push([r.label,r.preview,r.detail]);return answers.shift()??{allow:false};}}});
  agent.capabilities=['completion','tools'];agent.undoStack.push([]);
  const {handlers}=agent.buildTools();
  let screen='';
  process.stdout.write=(b,...r)=>{screen+=b;r.find(f=>typeof f==='function')?.();return true;};
  const results=[];
  try{for(const [name,args] of s.calls){
    const {call}=parseToolCall({function:{name,arguments:args}}),a=call.function.arguments;
    const invalid=toolInputError(name,a,handlers,agent.mcp);
    results.push(invalid?{invalid}:await agent.executeTool(name,a,handlers,new AbortController().signal));
  }}finally{process.stdout.write=real;}
  const files=tree(cwd);agent.undo();
  // Spinner frames depend on timing; keep the finished lines only.
  screen=screen.replace(/\r[^\n]*?(?=\r|\n|$)/g,'').replace(/\x1b\[[0-9;?]*[A-Za-z]/g,'');
  out.push({name:s.name,results,confirms,screen,files,undone:tree(cwd)});
}
const text=JSON.stringify(out);
fs.writeFileSync(path.join(project,'result.json'),[cwdForms(path.join(project,'case')),cwdForms(project)].flat().reduce((t,p,i)=>t.replaceAll(p,i<2?'<CWD>':'<PROJECT>'),text));
function cwdForms(p){return [JSON.stringify(p).slice(1,-1),p.replaceAll('\\','/')];}
process.exit(0);
