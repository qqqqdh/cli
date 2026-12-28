import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import assert from 'node:assert/strict';


const pkg=JSON.parse(fs.readFileSync('package.json','utf8'));
const dir=path.resolve(process.env.OLLACODE_ARTIFACTS||'dist');
fs.mkdirSync(dir,{recursive:true});
const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-smoke-'));
const env={...process.env,HOME:tmp,USERPROFILE:tmp};
const npm=(cwd,...args)=>execFileSync(process.execPath,[process.env.npm_execpath,...args],{cwd,encoding:'utf8',timeout:180000});
try{
  const [pack]=JSON.parse(npm(process.cwd(),'pack','--json','--ignore-scripts','--pack-destination',dir));
  const file=path.join(dir,pack.filename);
  assert.ok(!pack.files.some(f=>f.path.startsWith('src/')||f.path.startsWith('bin/ollacode-core-')));
  // 한 플랫폼이라도 Go CLI가 빠지거나 버전이 다르면 패키지를 만들지 않습니다.
  for(const p of ['win32','darwin','linux'])for(const a of ['x64','arm64']){
    const name=`bin/ollacode-native-${p}-${a}${p==='win32'?'.exe':''}`;
    assert.ok(pack.files.some(f=>f.path===name),name+' 누락 · npm run build:core -- --all');
    assert.ok(fs.readFileSync(name).includes(pkg.version),name+' 버전 불일치');
  }
  assert.ok(!pack.files.some(f=>/^(test|node_modules|\.ollacode)\//.test(f.path)));
  npm(tmp,'install','--ignore-scripts','--no-audit','--no-fund','--prefer-offline',file);
  const cli=path.join(tmp,'node_modules',pkg.name,'bin','ollacode.js');
  const run=(...args)=>execFileSync(process.execPath,[cli,...args],{cwd:tmp,env,encoding:'utf8',timeout:20000}).trim();
  assert.equal(run('--version'),pkg.version);
  assert.match(run('--help'),/team start/);
  execFileSync(process.execPath,['test/native-entry.test.js'],{env:{...env,OLLACODE_TEST_INSTALLED_BIN:cli},stdio:'inherit',timeout:150000});
  const native=path.join(path.dirname(cli),`ollacode-native-${process.platform}-${process.arch}${process.platform==='win32'?'.exe':''}`);
  assert.equal(execFileSync(native,['--help'],{cwd:tmp,env:{...env,PATH:''},encoding:'utf8'}).trim(),run('--help'));
  assert.match(run('update','status'),/자동 업데이트/);
  assert.match(run('update','github'),/GitHub/);
  assert.match(run('update','off'),/꺼짐/);
  assert.equal(JSON.parse(run('project-check')).truncated,false);
  assert.match(run('collab'),/duo-mcp/);
  assert.match(run('queue','list'),/작업 없음/);
  assert.match(run('--help'),/sandbox/);
  assert.match(run('trust'),/무시/);
  assert.match(run('skills'),/총/);
  assert.match(run('usage'),/기록/);
  const digest=createHash('sha256').update(fs.readFileSync(file)).digest('hex');
  fs.writeFileSync(file+'.sha256',digest+'  '+pack.filename+'\n');
  console.log('PASS clean install · '+pkg.version+' · '+pack.files.length+' files · '+digest);
}finally{fs.rmSync(tmp,{recursive:true,force:true});}
