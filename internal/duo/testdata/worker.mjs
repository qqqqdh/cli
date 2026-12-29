// Runs calls against the JavaScript modules. stdin: [[name, ...args], ...], stdout: results.
import fs from 'node:fs';
import path from 'node:path';
import {pathToFileURL} from 'node:url';
const load=n=>import(pathToFileURL(path.join(process.argv[2],n+'.js')).href);
const [D,L,R,W]=await Promise.all(['duo','duoLocal','duoRoles','duoWorkspace'].map(load));
const attempt=async f=>{try{return [await f()??null,''];}catch(e){return [null,e.message];}};
const edit=(cwd,edits)=>{for(const [name,text] of edits){
  const file=path.join(cwd,name);
  if(text===null){fs.rmSync(file,{force:true});continue;}
  fs.mkdirSync(path.dirname(file),{recursive:true});fs.writeFileSync(file,text);
}};
const api={
  roles:list=>Promise.all(list.map(s=>attempt(()=>{const {provider,model=''}=R.parseRole(s);return [provider,model];}))),
  commands:list=>Promise.all(list.map(s=>attempt(()=>{const {name,args}=R.parseDuoCommand(s);return [name,args];}))),
  files:list=>Promise.all(list.map(s=>attempt(()=>{const {architect,reviewer}=R.assignedFiles(s);return {architect,reviewer};}))),
  owns:list=>list.map(([paths,file])=>R.ownsPath(paths,file)),
  snapshots:async(cwd,rounds)=>{let last=await W.workspaceSnapshot(cwd),out=[];
    for(const edits of rounds){edit(cwd,edits);const next=await W.workspaceSnapshot(cwd,last);out.push(W.changedFiles(last,next).sort());last=next;}
    return out;},
  local:async(host,root,list)=>{const out=[];for(const [i,c] of list.entries()){
    const cwd=path.join(root,String(i));edit(cwd,c.files);
    out.push(await attempt(async()=>(await L.runLocalStage({cwd,model:'m:1',prompt:c.prompt,access:c.access,review:c.review,role:c.role,
      allowedFiles:c.assigned??undefined,collectAssignments:c.want,observed:c.observed,allowSatisfied:c.satisfied,
      config:{ollamaHost:host+'/js/'+i,numCtx:4096,keepAlive:'5m'}})).text));
  }return out;},
  run:async(root,list)=>{const out=[];for(const [i,c] of list.entries()){
    const cwd=path.join(root,String(i)),calls=[],stages=[],stopper=new AbortController();edit(cwd,c.files);
    const run=async(provider,o)=>{
      const step=c.steps[calls.length]??{edits:[],text:'DUO_STATUS: OK'};
      calls.push([provider,o.prompt,o.access,o.model??'',o.role,o.review,o.observed,o.allowSatisfied,o.collectAssignments,o.allowedFiles??null,o.timeoutMs,o.cwd===cwd]);
      edit(cwd,step.edits);
      if(step.stop)stopper.abort(Error(step.stop));
      if(step.fail)throw Error(step.fail);
      return {text:step.text};
    };
    out.push([...await attempt(()=>D.runDuo(c.name,c.input,{cwd,signal:stopper.signal,config:c.config,run,progress:async(l,n)=>{stages.push([l,n]);}})),calls,stages]);
  }return out;},
};
let input='';for await(const part of process.stdin.setEncoding('utf8'))input+=part;
const out=[];
for(const [name,...args] of JSON.parse(input))out.push(await api[name](...args)??null);
process.stdout.write(JSON.stringify(out));
