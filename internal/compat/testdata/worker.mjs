// Runs calls against the JavaScript modules. stdin: [[name, ...args], ...], stdout: results.
// HOME, USERPROFILE and cwd are set by the Go test.
import fs from 'node:fs';
import path from 'node:path';
import {randomUUID} from 'node:crypto';
import {pathToFileURL} from 'node:url';
const src=process.argv[2],load=n=>import(pathToFileURL(path.join(src,n+'.js')).href);
const stamp=Date.prototype.toLocaleString;
Date.prototype.toLocaleString=function(){return stamp.call(this,'ko-KR');};
const [vault,sessions,guard,trust,config,pending,usage,economy,profiles,checkpoints,skills,ui]=await Promise.all(
  ['vault','sessions','guard','trust','config','pending','usage','economy','profiles','checkpoints','skills','ui'].map(load));
// The two history functions are private to repl.js; run their real source.
const repl=fs.readFileSync(path.join(src,'repl.js'),'utf8').replaceAll('\r\n','\n');
const cut=name=>{const at=repl.indexOf('\nfunction '+name+'('),end=repl.indexOf('\n}\n',at);if(at<0||end<0)throw Error('repl.js · '+name);return repl.slice(at,end+3);};
const history=new Function('fs','path','randomUUID','seal','unseal','mask','println','yellow',cut('loadHistory')+cut('rememberHistory')+'return {loadHistory,rememberHistory};')(
  fs,path,randomUUID,vault.seal,vault.unseal,guard.mask,s=>{throw Error(s);},s=>s);
const cwd=process.cwd(),historyFile=()=>trust.storage(cwd,'input-history-v2')+'.jsonl';
const registry=external=>new skills.SkillRegistry({cwd,externalDirs:external??[]});
const row=s=>[s.name,s.description,s.argumentHint,s.dir,s.source,s.core];
const api={
  seal:vault.seal,unseal:vault.unseal,
  mask:list=>list.map(guard.mask),oneLine:list=>list.map(s=>ui.oneLine(s,20)),
  lower:list=>list.map(s=>s.toLowerCase()),fixed:list=>list.map(([x,d])=>x.toFixed(d)),
  storage:(dir,kind)=>trust.storage(dir,kind),trust:a=>trust.trust(cwd,a),
  config:()=>{const c=config.loadConfig(cwd);for(const s of Object.values(c.mcpServers))if(s.builtin){delete s.command;delete s.args;delete s.env;}return JSON.stringify(c);},
  choose:config.saveModelChoice,
  save:s=>{sessions.saveSession(s);return null;},list:()=>sessions.listSessions(cwd),archived:()=>sessions.archived(cwd),markdown:sessions.exportMarkdown,
  remember:list=>{let h=history.loadHistory(historyFile());for(const t of list)h=history.rememberHistory(h,t,historyFile());return h;},
  history:()=>history.loadHistory(historyFile()),
  recover:()=>new pending.Recovery(cwd).list(),
  pend:(request,items,closed)=>{const r=new pending.Recovery(cwd);r.save(request,items,'js',closed);return r.file;},
  profile:(cfg,action)=>{const text=profiles.profile(cwd,cfg,action);return [text,cfg,usage.budget()];},
  loadText:(text,cfg,start)=>{
    const file=trust.storage(cwd,'profiles')+'.json';
    fs.mkdirSync(path.dirname(file),{recursive:true});fs.writeFileSync(file,text);usage.budget(start);
    try{return {ok:true,text:profiles.profile(cwd,cfg,'load'),cfg,budget:usage.budget()};}catch{return {ok:false,cfg,budget:usage.budget()};}
  },
  budget:usage.budget,
  track:async(kind,calls)=>{await usage.track(cwd,kind,async()=>{for(const [p,m,u] of calls)usage.meter(p,m,u);});return null;},
  usage:a=>usage.usage(cwd,a),costs:economy.costs,
  checkpoint:a=>checkpoints.checkpoint(cwd,a),
  frontmatter:list=>list.map(t=>{const {meta,body}=skills.parseFrontmatter(t);return [meta,body];}),
  skills:external=>registry(external).list().map(row),
  search:(external,q)=>q.map(x=>registry(external).search(x).map(s=>s.name)),
  suggest:(external,q)=>q.map(x=>registry(external).suggest(x).map(s=>s.name)),
  render:(external,name,args)=>{const r=registry(external);return r.render(r.get(name),args);},
};
let input='';for await(const part of process.stdin.setEncoding('utf8'))input+=part;
const out=[];
for(const [name,...args] of JSON.parse(input))out.push(await api[name](...args)??null);
const send=()=>new Promise(ok=>process.stdout.write(JSON.stringify(out)+'\n',ok));
await send();
if(process.env.HOLD)setInterval(()=>{},1000); // stay alive as the owner of a recovery record
