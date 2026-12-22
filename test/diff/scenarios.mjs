import fs from 'node:fs';
import path from 'node:path';
const put=(f,data)=>dir=>{fs.mkdirSync(path.dirname(path.join(dir,f)),{recursive:true});fs.writeFileSync(path.join(dir,f),data);};
const lines=(n,eol='\n')=>Array.from({length:n},(_,i)=>'줄 '+(i+1)).join(eol);
const read=(name,setup,args={path:'a.txt'},o={})=>({name:'read · '+name,setup,calls:[['read_file',args]],...o});
const win=process.platform==='win32';
export const scenarios=[
  read('LF',put('a.txt','a\nb\n')),read('CRLF',put('a.txt','a\r\nb\r\n')),read('혼합 줄바꿈',put('a.txt','a\r\nb\nc\rd\r\r\ne\r')),
  read('빈 파일',put('a.txt','')),read('BOM',put('a.txt','\ufeffbom')),read('U+2028과 제어 문자',put('a.txt','x\u2028y\u2029z\x01\x7f<&>"\\')),
  read('한글·이모지',put('a.txt','안녕 👩‍👩‍👧 가각')),read('잘못된 UTF-8',put('a.txt',Buffer.from([0x61,0xff,0x62]))),
  read('UTF-8 서로게이트',put('a.txt',Buffer.from([0xed,0xa0,0x80]))),read('NUL',put('a.txt','a\0b')),
  read('기본 2000줄',put('a.txt',lines(2500))),read('빠른 모드 250줄',put('a.txt',lines(300)),undefined,{fast:true}),
  read('빠른 모드 limit',put('a.txt',lines(600)),{path:'a.txt',limit:400},{fast:true}),
  ...[[1,2],[3,2],[9,5],[10,1],[11,3],[0,3],[-5,2],[2,0],[2,-1],[1,-3],[99999999,1],[1e21,1]].map(([offset,limit])=>
    read(`offset ${offset} limit ${limit}`,put('a.txt',lines(10)),{path:'a.txt',offset,limit})),
  read('문자열 숫자',put('a.txt',lines(10)),{path:'a.txt',offset:'3',limit:'2'}),read('null 인자',put('a.txt',lines(3)),{path:'a.txt',offset:null,limit:''}),
  read('소수 offset',put('a.txt','x'),{path:'a.txt',offset:1.5}),read('path 없음',null,{}),read('path 형식',null,{path:3}),
  read('4 MiB 정확히',put('a.txt',Buffer.alloc(4194304,'abcdefg\n'))),read('4 MiB 초과',put('a.txt',Buffer.alloc(4194305,97))),
  read('없는 파일',null),read('없는 폴더',null,{path:'no/such/a.txt'}),read('파일 아래 경로',put('a.txt','x'),{path:'a.txt/b'}),
  read('폴더',put('d/a.txt','x'),{path:'d'}),read('작업 폴더',null,{path:'.'}),read('빈 경로',null,{path:''}),
  ...['../result.json','..','d/../../x','.env','.ENV','.env.local','d/.git/config','.ssh/id','Secrets.json','secret.txt','credentials','id_rsa','id_ed25519.pub','k.PEM','k.key','a.txt:x','a.txt.','a.txt ','a\u0001','\u017fecret','a:b']
    .map(p=>read('경로 '+JSON.stringify(p),dir=>{put('a.txt','x')(dir);put('d/a.txt','x')(dir);},{path:p})),
  ...(win?['C:\\Windows\\win.ini','\\Windows\\win.ini','Z:\\x','\\\\localhost\\c$\\x','NUL','d\\a.txt','A.TXT','D/A.txt','\\\\?\\C:\\x']:['/etc/passwd']).map(p=>
    read('경로 '+p,dir=>{put('a.txt','x')(dir);put('d/a.txt','x')(dir);},{path:p})),
  read('하드링크',dir=>{put('b.txt','x')(dir);fs.linkSync(path.join(dir,'b.txt'),path.join(dir,'a.txt'));}),
  read('폴더 링크',dir=>{put('d/a.txt','x')(dir);fs.symlinkSync(path.join(dir,'d'),path.join(dir,'l'),'junction');},{path:'l/a.txt'}),
  read('제한 모드',put('a.txt','x'),undefined,{restricted:true}),read('제한 모드 점 파일',put('.x','x'),{path:'.x'},{restricted:true}),
  // Not moved yet: these pin the baseline that stage 1 has to reproduce.
  {name:'write 승인',setup:put('a.txt','old\r\n'),answers:[{allow:true}],calls:[['write_file',{path:'a.txt',content:'new\n'}]]},
  {name:'write 거절',setup:put('a.txt','old'),answers:[{allow:false,reason:'싫어요'}],calls:[['write_file',{path:'a.txt',content:'new'}]]},
  {name:'write 새 폴더',mode:'acceptEdits',calls:[['write_file',{path:'n/m/a.txt',content:'x'}]]},
  {name:'edit CRLF 유지',setup:put('a.txt','a\r\nb\r\nc'),mode:'auto',calls:[['edit_file',{path:'a.txt',old_string:'a\nb',new_string:'x\ny\nz'}]]},
  {name:'edit 혼합 줄바꿈',setup:put('a.txt','a\r\nb\na\r\nb\n'),mode:'auto',calls:[['edit_file',{path:'a.txt',old_string:'b',new_string:'1\n2',replace_all:true}]]},
  {name:'edit 중복',setup:put('a.txt','a a'),mode:'auto',calls:[['edit_file',{path:'a.txt',old_string:'a',new_string:'b'}]]},
  {name:'항상 허용은 같은 인자만',answers:[{allow:true,always:true},{allow:false}],calls:[['write_file',{path:'a',content:'1'}],['write_file',{path:'a',content:'1'}],['write_file',{path:'a',content:'2'}]]},
  {name:'list·glob·grep',setup:dir=>{put('d/a.js','foo\nbar')(dir);put('b.js','Foo')(dir);put('.env','foo')(dir);},
    calls:[['list_dir',{}],['glob',{pattern:'**/*.js'}],['grep',{pattern:'foo',ignore_case:true}],['grep',{pattern:'none'}]]},
  {name:'shell 종료 코드',mode:'auto',calls:[['run_shell',{command:'echo hi; exit 3'}]]},
];
