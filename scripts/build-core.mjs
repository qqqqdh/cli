// Build the native CLI and the local compatibility test bridge.
import {execFile} from 'node:child_process';
import fs from 'node:fs';
import {promisify} from 'node:util';
import {fileURLToPath} from 'node:url';
const root=fileURLToPath(new URL('..',import.meta.url));
const {version}=JSON.parse(fs.readFileSync(root+'/package.json','utf8'));
const targets=process.argv.includes('--all')
  ?['win32','darwin','linux'].flatMap(p=>['x64','arm64'].map(a=>[p,a])):[[process.platform,process.arch]];
async function build(platform,arch,kind,command){
  const out=`bin/ollacode-${kind}-${platform}-${arch}${platform==='win32'?'.exe':''}`;
  await promisify(execFile)('go',['build','-trimpath','-buildvcs=false','-ldflags',`-s -w -X main.version=${version}`,'-o',out,'./cmd/'+command],
    {cwd:root,env:{...process.env,CGO_ENABLED:'0',GOOS:platform==='win32'?'windows':platform,GOARCH:arch==='x64'?'amd64':arch}});
  console.log(out+' · '+version+' · '+(fs.statSync(root+'/'+out).size/1048576).toFixed(1)+' MiB');
}
if(!process.argv.includes('--all'))await build(process.platform,process.arch,'core','ollacode-core');
for(const [platform,arch] of targets)await build(platform,arch,'native','ollacode-agent-preview');
