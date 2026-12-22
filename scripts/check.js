import fs from 'node:fs';
import path from 'node:path';
import {spawnSync} from 'node:child_process';
import assert from 'node:assert/strict';
const pkg=JSON.parse(fs.readFileSync('package.json','utf8'));
const lock=JSON.parse(fs.readFileSync('package-lock.json','utf8'));
assert.equal(pkg.version,lock.version);
assert.equal(pkg.version,lock.packages[''].version);
assert.deepEqual(pkg.dependencies,lock.packages[''].dependencies);
assert.deepEqual(pkg.optionalDependencies,lock.packages[''].optionalDependencies);
let count=0;
for(const d of ['bin','src','scripts','test','qa-repro']){
 for(const name of fs.readdirSync(d,{recursive:true})){
  if(!/\.[cm]?js$/.test(name))continue;
  const file=path.join(d,name);
  const js=fs.readFileSync(file,'utf8');
  assert.doesNotMatch(js,/^(<<<<<<< |>>>>>>> )/m,file);
  const result=spawnSync(process.execPath,['--check',file],{windowsHide:true,encoding:'utf8'});
  assert.equal(result.status,0,result.stderr||file);
  count++;
 }
}
console.log('PASS syntax, merge markers and package metadata · '+count);
