import fs from 'node:fs';
import path from 'node:path';
const put=(f,data)=>dir=>{fs.mkdirSync(path.dirname(path.join(dir,f)),{recursive:true});fs.writeFileSync(path.join(dir,f),data);};
const lines=(n,eol='\n')=>Array.from({length:n},(_,i)=>'줄 '+(i+1)).join(eol);
const read=(name,setup,args={path:'a.txt'},o={})=>({name:'read · '+name,setup,calls:[['read_file',args]],...o});
const win=process.platform==='win32';
const sh=(name,win32,posix=win32,o={})=>({name:'shell · '+name,mode:'auto',calls:[['run_shell',{command:win?win32:posix,...o.args}]],...o});
const edit=(name,text,old_string,new_string,o={})=>({name:'edit · '+name,setup:text===null?undefined:put('a.txt',text),mode:'auto',calls:[['edit_file',{path:'a.txt',old_string,new_string,...o.args}]]});
const eols=['a\nb\nc','a\r\nb\r\nc\r\n','a\r\nb\nc\r\n','a\nb\r\nc','a\rb\rc','abc',''];
const hard=dir=>{put('b.txt','x')(dir);fs.linkSync(path.join(dir,'b.txt'),path.join(dir,'a.txt'));};
const link=dir=>{put('d/a.txt','x')(dir);fs.symlinkSync(path.join(dir,'d'),path.join(dir,'l'),'junction');};
const edits=[
  ...eols.flatMap((t,i)=>[['b','1\n2'],['a\nb','x\ny'],['a\r\nb','x\r\ny\nz'],['c','c\n']].flatMap(([o,n],j)=>[false,true].map(all=>edit(`줄바꿈 ${i}.${j} ${all}`,t,o,n,{args:{replace_all:all}})))),
  edit('여러 곳 모두','aXaXa\r\na','a','$& $1\n',{args:{replace_all:true}}),edit('빈 검색','a','','b'),edit('같은 내용','a','a','a'),edit('겹치는 검색','aaaa','aa','b',{args:{replace_all:true}}),
  edit('BOM과 이모지','\ufeff안녕 👩‍👩‍👧\n','안녕','반가워 👋'),edit('없는 파일',null,'a','b'),edit('바이너리','a\0b','a','b'),edit('마지막 개행','a\nb\n','b\n','b'),
  {name:'edit 승인 화면',setup:put('a.txt',lines(30,'\r\n')),answers:[{allow:true}],calls:[['edit_file',{path:'a.txt',old_string:'줄 15\n',new_string:'새 줄\n추가\n'}]]},
  {name:'edit 연속과 되돌리기',setup:put('a.txt','1\r\n'),mode:'auto',calls:[['edit_file',{path:'a.txt',old_string:'1',new_string:'2'}],['write_file',{path:'a.txt',content:'3'}],['write_file',{path:'n.txt',content:''}]]},
  {name:'write 빈 내용과 개행',setup:put('a.txt','x'),mode:'auto',calls:[['write_file',{path:'a.txt',content:''}],['write_file',{path:'b.txt',content:'가\r\n\u2028\t'}]]},
  ...['.env','../x','d','a.txt/b','a.txt/b/c','new/deep/a','k.pem','a.txt:s','l/a.txt','a.txt'].flatMap(p=>['write_file','edit_file'].map(t=>({name:t+' 경로 '+p,mode:'auto',setup:p==='a.txt'?hard:p.startsWith('a.txt/')?put('a.txt','x'):link,
    calls:[[t,t==='write_file'?{path:p,content:'z'}:{path:p,old_string:'x',new_string:'z'}]]}))),
  {name:'write 4 MiB 초과 파일',setup:put('a.txt',Buffer.alloc(4194305,97)),mode:'auto',calls:[['write_file',{path:'a.txt',content:'z'}]]},
  {name:'승인 중 파일 변경',setup:put('a.txt','old'),answers:[{allow:true}],during:put('a.txt','other'),calls:[['write_file',{path:'a.txt',content:'new'}]]},
  {name:'승인 중 파일 생성',answers:[{allow:true}],during:put('a.txt','other'),calls:[['write_file',{path:'a.txt',content:'new'}]]},
  {name:'읽기 전용 파일',setup:dir=>{put('a.txt','x')(dir);fs.chmodSync(path.join(dir,'a.txt'),0o444);},mode:'auto',calls:[['write_file',{path:'a.txt',content:'z'}]]},
];
const every=[['read_file',{path:'a.txt'}],['list_dir',{path:'.'}],['glob',{pattern:'*'}],['grep',{pattern:'x'}],['write_file',{path:'a.txt',content:'y'}],['edit_file',{path:'a.txt',old_string:'y',new_string:'z'}],['run_shell',{command:'echo hi'}],['mcp__s__t',{q:1}],['load_note',{}]];
const mark=name=>({description:'',parameters:{type:'object',properties:{}},name,run:async()=>'실행 '+name});
const extra=[{name:'mcp__s__t',kind:'mcp',server:'s',tool:{name:'t',description:'',inputSchema:{type:'object'},annotations:{readOnlyHint:true}}},{name:'load_note',kind:'builtin',tool:{...mark('load_note'),readOnly:true}}];
const policy=o=>JSON.stringify({policies:{ollama:o}});
const policies=['ask','acceptEdits','auto','이상한 값'].flatMap(mode=>[false,true].flatMap(restricted=>[undefined,...['read','write','shell','mcp'].map(k=>policy({[k]:false})),policy({write:true}),'\ufeff'+policy({read:false,shell:false}),policy({shell:'no'}),'{깨진']
  .map((config,i)=>({name:`정책 ${mode} 제한 ${restricted} ${i}`,mode,restricted,config,extra,setup:put('a.txt','x'),answers:every.map((_,k)=>k%2?{allow:false,reason:'이유 '+k}:{allow:true}),calls:every}))));
policies.push(...['.x','d/.x','a.txt.','k.PEM','l/a.txt','../a','a.txt:x','','d'].map(p=>({name:'제한 경로 '+p,restricted:true,mode:'auto',setup:link,calls:[['read_file',{path:p}],['list_dir',{path:p}],['write_file',{path:p,content:'1'}]]})));
const forest=dir=>{for(const f of ['a.js','b.ts','B.JS','.hidden.js','읽기.md','a b.txt','[x].js','d/a.js','d/e/f/g.js','d/e/h.ts','d/.git/c.js','node_modules/m/i.js','d/dist/x.js','build','src/a.js','src/b/a.test.js','src/b/dist','src/😀.js','src/ab.js','src/abc.js','src/.env','src/credentials.js','zz/index.html'])put(f,'foo '+f+'\r\nBar(1)\n끝 foo.bar')(dir);link(dir);};
const globs=['*','**','**/*','**/*.js','*.js','*.JS','src/*.js','src/**','src/**/*.js','./src/*.js','./**/*.js','src/','src','src//a.js','src/./a.js','**/a.js','**/b/**','d/**/g.js','*/*.js','*/**/a.js','{src,d}/*.js','{a,b}.{js,ts}','src/{a,b/a.test}.js','**/{a,g}.js','{**/*.ts,*.md}',
  'src/a?.js','src/a??.js','?.js','src/[a-b]*.js','src/[!a]*.js','src/[^a]*.js','[[]x].js','\\[x\\].js','[x].js','[[:alpha:]].*','src/a*(b|c).js','src/!(a|ab).js','src/@(a|abc).js','src/+(a|b)*.js','**/!(a).js','!(*.js)','.*','**/.*','**/.git/**','.*.js','*.{js','*.}','{a}.js','{a,b','$','*.md','*b*','읽*','a b.txt','a\\b','src\\*.js','**/**/*.ts','**/','*/','none/*.js','/etc/*','../*','C:/*','**.js','***','{.,x}./*','','l/*','src/😀.js','src/?.js','src/??.js','NODE_MODULES/**','Src/*.js'];
const greps=['foo','\\b끝','기\\b','a[^]j','FOO','fo+','^Bar\\(\\d\\)$','bar$','foo\\.bar','(foo) \\w','a|b','[^a-z ]\\.','(?<=foo )a','a(?=\\.js)','(?!foo)^.','(.)\\1','(?<n>o)\\k<n>','\\bjs\\b','\\s','\\S+\\s\\S+','[\\s\\S]{40}','[]','[^]','끝','\\u{1}','\\x66oo','\\u0066oo','\\cA','\\h','\\z','\\A','[\\w-]+\\(','[a\\-z]','a{,2}','a{','}',']','x*','.','\\.','\\/','\\0','\\p{L}','(','[',')','*a','a**','\\','(?a)','[z-a]','a{2,1}','(?i:FOO)','\\d{1,2}','$^','^$','[[]','\\q'];
const searches=[
  ...globs.map(pattern=>({name:'glob '+pattern,setup:forest,calls:[['glob',{pattern}]]})),
  {name:'glob 하위 폴더',setup:forest,calls:[['glob',{pattern:'**/*.js',path:'src'}],['glob',{pattern:'*',path:'a.js'}],['glob',{pattern:'*',path:'없음'}],['glob',{pattern:'*',path:'.env'}]]},
  {name:'glob 300개 한도',setup:dir=>{for(let i=0;i<340;i++)put('f'+i%7+'/'+i+'.js','x')(dir);},calls:[['glob',{pattern:'**/*.js'}]]},
  ...greps.flatMap(pattern=>[false,true].map(ignore_case=>({name:`grep ${pattern} ${ignore_case}`,setup:forest,calls:[['grep',{pattern,ignore_case}]]}))),
  {name:'grep 경로',setup:forest,calls:[['grep',{pattern:'foo',path:'src'}],['grep',{pattern:'foo',path:'a.js'}],['grep',{pattern:'foo',path:'없음'}],['grep',{pattern:'foo',path:'../x'}]]},
  {name:'grep 바이너리와 큰 파일',setup:dir=>{put('a.txt','foo')(dir);put('b.bin','foo\0')(dir);},calls:[['grep',{pattern:'foo'}]]},
  {name:'grep 2 MB 이상 건너뜀',setup:dir=>{put('a.txt','foo'.repeat(700000))(dir);put('b.txt','foo'+'가'.repeat(400))(dir);},calls:[['grep',{pattern:'foo'}]]},
  {name:'grep 200개 한도',setup:dir=>{put('a.txt','foo\n'.repeat(150))(dir);put('b.txt','foo\n'.repeat(150))(dir);},calls:[['grep',{pattern:'foo'}]]},
  {name:'list 정렬과 종류',setup:forest,calls:[['list_dir',{}],['list_dir',{path:'src'}],['list_dir',{path:'a.js'}],['list_dir',{path:'없음'}],['list_dir',{path:'l'}]]},
  {name:'list 빈 폴더',calls:[['list_dir',{path:''}]]},
];
const out=n=>`node -e "process.stdout.write('x'.repeat(${n}))"`;
const shells=[
  sh('한글과 표준 오류',"Write-Output '안녕'; [Console]::Error.WriteLine('오류')","echo 안녕; echo 오류 >&2"),sh('출력 없음','$null','true'),sh('없는 명령','no-such-command-qa'),
  sh('실패 코드','cmd /c exit 7','exit 7'),sh('256 KiB 정확히',out(262144)),sh('256 KiB 초과',out(262145)),sh('한글 중간에서 잘림',`node -e "process.stdout.write('가'.repeat(100000))"`),
  sh('잘못된 UTF-8',`node -e "process.stdout.write(Buffer.from([97,0xed,0x95,98,0xff,0xf0,0x9f,0x98,99]))"`),
  sh('시간 초과',"Start-Sleep 20","sleep 20",{args:{timeout_ms:2500}}),
  sh('시간 초과 전 출력',"[Console]::Out.WriteLine('a'); [Console]::Out.Flush(); Start-Sleep 120","echo a; sleep 20",{args:{timeout_ms:win?45000:2500}}),
  sh('작업 폴더와 환경','(Get-Location).Path; $env:HOME','pwd; echo $HOME'),
  {name:'shell · 승인과 항상 허용',answers:[{allow:true,always:true},{allow:false,reason:'그만'}],calls:[['run_shell',{command:'echo 1'}],['run_shell',{command:'echo 1'}],['run_shell',{command:'echo 2'}]]},
];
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
  ...edits,...policies,...searches,...shells,
];
