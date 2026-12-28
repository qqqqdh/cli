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
  let cli;
  const stage=path.join(tmp,'package');
  fs.mkdirSync(path.join(stage,'bin'),{recursive:true});
  for(const f of ['skills','README.md','CHANGELOG.md','LICENSE'])if(fs.existsSync(f))fs.cpSync(f,path.join(stage,f),{recursive:true});
  const {name,version,description,license}=pkg;
  for(const p of ['win32','darwin','linux'])for(const a of ['x64','arm64']){
    const target=p+'-'+a,ext=p==='win32'?'.exe':'',bin='bin/ollacode'+ext;
    const source='bin/ollacode-native-'+target+ext;
    assert.ok(fs.readFileSync(source).includes(version),source+' 버전 불일치');
    const dest=path.join(dir,target);
    fs.mkdirSync(dest,{recursive:true});
    fs.copyFileSync(source,path.join(stage,bin));
    fs.chmodSync(path.join(stage,bin),0o755);
    fs.writeFileSync(path.join(stage,'package.json'),JSON.stringify({
      name,version,description,license,os:[p],cpu:[a],bin:{ollacode:bin},files:[bin,'skills','CHANGELOG.md']
    }));
    const [pack]=JSON.parse(npm(stage,'pack','--json','--ignore-scripts','--pack-destination',dest));
    assert.deepEqual(pack.files.filter(f=>f.path.startsWith('bin/')).map(f=>f.path),[bin]);
    assert.ok(!pack.files.some(f=>/^(src|test|node_modules|\.ollacode)\//.test(f.path)));
    const file=path.join(dest,pack.filename);
    const digest=createHash('sha256').update(fs.readFileSync(file)).digest('hex');
    fs.writeFileSync(file+'.sha256',digest+'  '+pack.filename+'\n');
    if(p===process.platform&&a===process.arch){
      npm(tmp,'install','--ignore-scripts','--no-audit','--no-fund','--offline',file);
      cli=path.join(tmp,'node_modules',name,bin);
      assert.equal(createHash('sha256').update(fs.readFileSync(cli)).digest('hex'),createHash('sha256').update(fs.readFileSync(source)).digest('hex'));
    }
  }
  assert.ok(cli,'unsupported platform');
  const installed='node_modules/.bin/ollacode';
  const options={cwd:tmp,env:{...env,PATH:''},encoding:'utf8',timeout:60000};
  const versionOutput=process.platform==='win32'
    ?execFileSync(process.env.ComSpec,['/d','/c','node_modules\\.bin\\ollacode.cmd --version'],options)
    :execFileSync(path.join(tmp,installed),['--version'],options);
  assert.equal(versionOutput.trim(),version);
  const run=(...args)=>execFileSync(cli,args,{...options,env}).trim();
  assert.equal(run('--version'),pkg.version);
  assert.match(run('--help'),/team start/);
  execFileSync(process.execPath,['test/native-entry.test.js'],{env:{...env,OLLACODE_TEST_INSTALLED_BIN:cli},stdio:'inherit',timeout:150000});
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
  console.log('PASS clean install · '+pkg.version+' · '+process.platform+'-'+process.arch+' · Go');
}finally{fs.rmSync(tmp,{recursive:true,force:true,maxRetries:5});}
