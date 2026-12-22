import {execFileSync} from 'node:child_process';
import path from 'node:path';
import fs from 'node:fs';
import assert from 'node:assert/strict';
import {team} from '../src/team.js';
import {storage} from '../src/trust.js';
import {track,usage} from '../src/usage.js';
const [source,output]=process.argv.slice(2);
const root=path.resolve(output);
function git(cwd,...args){return execFileSync('git',args,{cwd,windowsHide:true,encoding:'utf8'}).trim();}
assert.ok(!fs.existsSync(root));
git(process.cwd(),'clone','-q','--no-hardlinks','-c','core.autocrlf=false',source,root);
const files=git(root,'ls-files').split('\n');
const module=fs.readFileSync(path.join(root,'p0/go.mod'),'utf8').split(/\s+/)[1];
assert.ok(['golang.org/x/tools','golang.org/x/net'].includes(module));
const specs=module.endsWith('tools')?[
 ['go/ast/astutil','astutil','func OllaHasAlias(f *ast.File, alias string) bool','Find explicit nonempty import alias by exact name, ignore nil file, nil specs and unnamed imports. Use go/ast.'],
 ['container/intsets','intsets','func OllaCommon(a,b []int) []int','Use Sparse to return sorted distinct intersection including negatives without modifying inputs.'],
 ['go/cfg','cfg','func OllaLeaves(start *Block) int','Count distinct reachable blocks with no non-nil successor, including start. Ignore nil edges. Handle cycles. Nil start returns zero.']
]:[
 ['html','html','func OllaImages(root *Node) []string','Walk subtree including root in document order collecting first nonempty src attribute from each img element. Ignore comments and nil root. Preserve duplicates.'],
 ['http/httpguts','httpguts','func OllaAllowed(name,value string) bool','Require ValidHeaderFieldName and ValidHeaderFieldValue and disallow Host and Connection case insensitively.'],
 ['html/atom','atom','func OllaKnown(names []string) int','Count distinct known nonzero atoms using Lookup after lowercasing names. Ignore unknowns.']
];
let id,record;
const models={claude:{model:'sonnet',effort:'high'},codex:{model:'gpt-6.3-astra',effort:'medium'},antigravity:{model:'gemini-4-neon-medium',effort:'medium'}};
const options={models,confirm:async()=>true,report:s=>{console.log(s.slice(0,120));if(/^[a-f0-9]{8}-/.test(s))id=s.slice(0,12)}};
const input=specs.map(([dir,pkg,fn,description])=>'Only create p0/'+dir+'/olla_feature.go in existing package '+pkg+' with '+fn+'. '+description+' Standard library only, no commands, no tests, no commits, no other changes.').join(' | ');
console.log(await track(root,'field',()=>team(root,'start '+input,options),t=>record=t));
const folder=path.join(storage(root,'teams'),id);
const state=JSON.parse(fs.readFileSync(path.join(folder,'state.json')));
const workers=Object.values(state.workers);
assert.equal(workers.length,3);
const overlap=Math.min(...workers.map(w=>w.ended))-Math.max(...workers.map(w=>w.started));
assert.ok(overlap>0);assert.equal(state.status,'적용 대기');
for(const [name,choice] of Object.entries(models)){
  assert.equal(state.workers[name].model,choice.model);
  assert.equal(state.workers[name].effort,choice.effort);
}
const changed=git(path.join(folder,'merged'),'diff','--cached','--name-only').split(/\r?\n/);
assert.deepEqual(changed.sort(),specs.map(([d])=>'p0/'+d+'/olla_feature.go').sort());
console.log(await team(root,'apply '+id,options));
for(const f of changed)assert.ok(fs.existsSync(path.join(root,f)));
fs.writeFileSync(root+'.json',JSON.stringify({module,files:files.length,moduleFiles:files.filter(f=>f.startsWith('p0/')).length,id,changed,overlap,workers,record,audit:usage(root,'audit')},null,2));
console.log('PASS',overlap);
