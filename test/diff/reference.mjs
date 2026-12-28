// Only the legacy JS objects and fixture callbacks live on this side of the pipe.
import path from 'node:path';
import {pathToFileURL} from 'node:url';
import {createInterface} from 'node:readline';
import {scenarios} from './scenarios.mjs';

const root=process.argv[2],cwd=path.join(process.cwd(),'case');
const load=n=>import(pathToFileURL(path.join(root,'src',n+'.js')).href);
process.stdout.columns=100;
const real=process.stdout.write.bind(process.stdout);
let agent;
async function invoke({index,fixture,undo}){
  if(fixture){
    const {cliChat}=await load('providers');
    process.env.FAKE_CASE=JSON.stringify(fixture);
    const r={name:fixture.name,chunks:[]};
    try{
      const signal=fixture.cancel?AbortSignal.timeout(700):undefined;
      for await(const m of cliChat(fixture.provider,{messages:[{role:'user',content:'안녕'}],tools:[{function:{name:'read_file'}}],signal},process.cwd()))r.chunks.push(m);
    }catch(e){r.error=[e.name,e.message];}
    return r;
  }
  if(undo){agent.undo();agent=null;return {};}
  const s=scenarios[index];
  s.setup?.(cwd);
  const [{Agent},{DEFAULT_CONFIG},{SkillRegistry},{McpManager},{parseToolCall,toolInputError}]=await Promise.all(['agent','config','skills','mcp','toolCalls'].map(load));
  const confirms=[],answers=[...(s.answers??[])];
  const config={...structuredClone(DEFAULT_CONFIG),provider:'ollama',permissionMode:s.mode??'ask',mcpServers:{},showStats:false,fast:!!s.fast,restricted:!!s.restricted};
  agent=new Agent({cwd,config,mcp:new McpManager(config),skills:new SkillRegistry({cwd,externalDirs:[]}),mcpServers:[],
    ui:{async confirm(r){confirms.push([r.label,r.preview,r.detail]);s.during?.(cwd,confirms.length);return answers.shift()??{allow:false};}}});
  agent.capabilities=['completion','tools'];agent.undoStack.push([]);
  const {handlers}=agent.buildTools();
  for(const t of s.extra??[])handlers.set(t.name,t);
  let screen='';
  process.stdout.write=(b,...r)=>{screen+=b;r.find(f=>typeof f==='function')?.();return true;};
  const results=[];
  try{for(const [name,args] of s.calls){
    const {call}=parseToolCall({function:{name,arguments:args}}),a=call.function.arguments;
    const invalid=toolInputError(name,a,handlers,agent.mcp);
    results.push(invalid?{invalid}:await agent.executeTool(name,a,handlers,new AbortController().signal));
  }}finally{process.stdout.write=real;}
  return {name:s.name,results,confirms,screen};
}
if(root==='--list'){
  real(JSON.stringify(scenarios.map(({name,config})=>({name,config}))));
}else{
  for await(const line of createInterface({input:process.stdin})){
    const result=await invoke(JSON.parse(line));
    await new Promise(resolve=>real(JSON.stringify(result)+'\n',resolve));
  }
  process.exit(0);
}
