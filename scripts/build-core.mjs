// Build the native CLI and the local compatibility test bridge.
import {execFileSync} from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
const root=fileURLToPath(new URL('..',import.meta.url));
const {version}=JSON.parse(fs.readFileSync(root+'/package.json','utf8'));
const all=process.argv.includes('--all'),ui=process.argv.includes('--ui');
const targets=all?['win32','darwin','linux'].flatMap(p=>['x64','arm64'].map(a=>[p,a])):[[process.platform,process.arch]];
const go=(args,env=process.env)=>execFileSync('go',args,{cwd:root,env,encoding:'utf8',stdio:['ignore','pipe','inherit']});

// The Windows reader reuses the backing array while the receiver can still be copying it.
// Remove this build-only replacement when ultraviolet transfers ownership upstream.
function windowsMod(tmp){
  const name='github.com/charmbracelet/ultraviolet';
  const {Dir}=JSON.parse(go(['mod','download','-json',name]));
  const copy=path.join(tmp,'uv'),mod=path.join(tmp,'build.mod');
  fs.cpSync(Dir,copy,{recursive:true});
  // Go's module cache directories are read-only. Only make the disposable copy writable.
  fs.chmodSync(copy,0o700);
  for(const entry of fs.readdirSync(copy,{recursive:true,withFileTypes:true})){
    if(entry.isDirectory())fs.chmodSync(path.join(entry.parentPath,entry.name),0o700);
  }
  const file=path.join(copy,'terminal_reader_windows.go');
  const source=fs.readFileSync(file,'utf8');
  if(!source.includes('readc <- buf.Bytes()'))throw Error('Review ultraviolet Windows buffer ownership');
  fs.chmodSync(file,0o644);
  fs.writeFileSync(file,source.replace('readc <- buf.Bytes()','readc <- bytes.Clone(buf.Bytes())'));
  for(const ext of ['mod','sum'])fs.copyFileSync(root+'/go.'+ext,path.join(tmp,'build.'+ext));
  go(['mod','edit','-modfile='+mod,'-replace='+name+'='+copy]);
  return '-modfile='+mod;
}
function build(platform,arch,out,command,flags=[]){
  go(['build',...flags,'-trimpath','-buildvcs=false','-ldflags',`-s -w -X main.version=${version}`,'-o',out,'./cmd/'+command],
    {...process.env,CGO_ENABLED:'0',GOOS:platform==='win32'?'windows':platform,GOARCH:arch==='x64'?'amd64':arch});
  console.log(out+' · '+version+' · '+(fs.statSync(root+'/'+out).size/1048576).toFixed(1)+' MiB');
}
const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'ollacode-build-'));
try{
  let win;
  for(const [p,a] of targets){
    const ext=p==='win32'?'.exe':'';
    const flags=p==='win32'?[win??=windowsMod(tmp)]:[];
    if(ui)build(p,a,'ui-check/preview'+ext,'ollacode-ui-preview',flags);
    else{
      if(!all)build(p,a,`bin/ollacode-core-${p}-${a}${ext}`,'ollacode-core');
      build(p,a,all?`bin/ollacode-native-${p}-${a}${ext}`:'bin/ollacode.exe','ollacode-agent-preview',flags);
    }
  }
}finally{fs.rmSync(tmp,{recursive:true,force:true,maxRetries:5});}
