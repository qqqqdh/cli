import {createHash} from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import {fileURLToPath} from 'node:url';

export const endpoint='https://api.github.com/repos/qqqqdh/cli/releases/latest';
export function selectRelease(data){
  if(data.draft||data.prerelease||!/^v\d{1,6}\.\d{1,6}\.\d{1,6}$/.test(data.tag_name))throw Error('공개 정식 릴리스가 필요합니다.');
  const version=data.tag_name.slice(1);
  const name='ollama-agent-cli-'+version+'.tgz';
  const asset=data.assets.find(a=>a.name===name);
  const expected='https://github.com/qqqqdh/cli/releases/download/'+data.tag_name+'/'+name;
  if(asset?.browser_download_url!==expected||!/^sha256:[a-f0-9]{64}$/.test(asset.digest)||!Number.isSafeInteger(asset.size)||asset.size<1||asset.size>33554432)
    throw Error('공식 배포 파일 또는 GitHub SHA-256 확인 실패');
  return {version,name,sha256:asset.digest.slice(7),url:expected,size:asset.size};
}
async function download(url,limit){
  for(let n=0;n<4;n++){
    const response=await fetch(url,{redirect:'manual',signal:AbortSignal.timeout(20000),headers:{'User-Agent':'Ollacode-updater'}});
    if([301,302,303,307,308].includes(response.status)){
      await response.body?.cancel();
      const dest=new URL(response.headers.get('location'),url);
      if(!['https://release-assets.githubusercontent.com','https://objects.githubusercontent.com','https://github.com'].includes(dest.origin))throw Error('배포 출처 불일치');
      url=dest.href;continue;
    }
    if(!response.ok)throw Error('GitHub HTTP '+response.status);
    const parts=[];let length=0;
    for await(const chunk of response.body){
      if((length+=chunk.length)>limit)throw Error('업데이트 크기 초과');
      parts.push(chunk);
    }
    return Buffer.concat(parts);
  }
  throw Error('리디렉션 횟수 초과');
}
if(process.argv[1]&&path.resolve(process.argv[1])===fileURLToPath(import.meta.url)){
  const release=selectRelease(JSON.parse(await download(endpoint,2000000)));
  if(process.argv[2]!==release.version){
    const bytes=await download(release.url,release.size);
    if(bytes.length!==release.size||createHash('sha256').update(bytes).digest('hex')!==release.sha256)throw Error('다운로드 무결성 검사 실패');
    release.signature=(await download(release.url+'.sig',1024)).toString().trim();
    fs.writeFileSync(release.name,bytes,{flag:'wx'});
  }
  console.log(JSON.stringify(release));
}
