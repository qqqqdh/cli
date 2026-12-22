import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';

const pkg=JSON.parse(fs.readFileSync('package.json','utf8'));
const dir=path.resolve(process.env.OLLACODE_ARTIFACTS||'dist');
fs.mkdirSync(dir,{recursive:true});
const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-smoke-'));
const env={...process.env,HOME:tmp,USERPROFILE:tmp};
const npm=(cwd,...args)=>execFileSync(process.execPath,[process.env.npm_execpath,...args],{cwd,encoding:'utf8',timeout:180000});
try{
  const [pack]=JSON.parse(npm(process.cwd(),'pack','--json','--ignore-scripts','--pack-destination',dir));
  const file=path.join(dir,pack.filename);
  assert.ok(pack.files.some(f=>f.path==='src/team.js'));
  // 한 플랫폼이라도 코어가 빠지거나 버전이 다르면 패키지를 만들지 않습니다.
  for(const p of ['win32','darwin','linux'])for(const a of ['x64','arm64']){
    const name=`bin/ollacode-core-${p}-${a}${p==='win32'?'.exe':''}`;
    assert.ok(pack.files.some(f=>f.path===name),name+' 누락 · npm run build:core -- --all');
    assert.ok(fs.readFileSync(name).includes(pkg.version),name+' 버전 불일치');
  }
  assert.ok(!pack.files.some(f=>/^(test|node_modules|\.ollacode)\//.test(f.path)));
  npm(tmp,'install','--ignore-scripts','--no-audit','--no-fund','--prefer-offline',file);
  const cli=path.join(tmp,'node_modules',pkg.name,'bin','ollacode.js');
  const run=(...args)=>execFileSync(process.execPath,[cli,...args],{cwd:tmp,env,encoding:'utf8',timeout:20000}).trim();
  assert.equal(run('--version'),pkg.version);
  assert.match(run('--help'),/team start/);
  fs.writeFileSync(path.join(tmp,'hello.txt'),'설치 확인');
  assert.match(execFileSync(process.execPath,['--input-type=module','-e',
    `import {builtinTools} from ${JSON.stringify(pathToFileURL(path.join(tmp,'node_modules',pkg.name,'src','tools.js')).href)};
    console.log(await builtinTools.find(t=>t.name==='read_file').run({path:'hello.txt'},{cwd:process.cwd()}))`],{cwd:tmp,env,encoding:'utf8',timeout:20000}),/1\t설치 확인/);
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
