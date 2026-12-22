import fs from 'node:fs';
import path from 'node:path';
import {execFileSync} from 'node:child_process';
const root=path.resolve(process.argv[2]);
const info=JSON.parse(fs.readFileSync(root+'.json'));
const tests=info.module==='golang.org/x/net'?{
  html:['"testing";"strings"','doc,err:=Parse(strings.NewReader("<img src=a><!--<img src=b>--><img><img src=a><img src=c>"));if err!=nil||strings.Join(OllaImages(doc),",")!="a,a,c"||len(OllaImages(nil))!=0{t.Fatal()}'],
  'http/httpguts':['"testing"','if OllaAllowed("Host","x")||OllaAllowed("cOnnection","x")||OllaAllowed("bad key","x")||OllaAllowed("X","a\\nb")||!OllaAllowed("X","yes"){t.Fatal()}'],
  'html/atom':['"testing"','if OllaKnown([]string{"div","DIV","img","zzzUnknown",""})!=2||OllaKnown(nil)!=0{t.Fatal()}']
}:{
  'go/ast/astutil':['"testing";"go/ast"','f:=&ast.File{Imports:[]*ast.ImportSpec{nil,{}, {Name:ast.NewIdent("foo")}}};if !OllaHasAlias(f,"foo")||OllaHasAlias(f,"")||OllaHasAlias(nil,"a")||OllaHasAlias(f,"Foo"){t.Fatal()}'],
  'container/intsets':['"testing";"reflect"','a:=[]int{3,-1,3,8};if !reflect.DeepEqual(OllaCommon(a,[]int{8,8,-1}),[]int{-1,8})||a[0]!=3||len(OllaCommon(nil,a))!=0{t.Fatal()}'],
  'go/cfg':['"testing"','a,b,c:=&Block{},&Block{},&Block{};a.Succs=[]*Block{b,b,a,c,nil};c.Succs=[]*Block{nil};if OllaLeaves(a)!=2||OllaLeaves(nil)!=0||OllaLeaves(c)!=1{t.Fatal()}']
};
const cwd=path.join(root,'p0');
for(const [dir,[imports,code]] of Object.entries(tests)){
  const file=path.join(cwd,dir,'olla_edge_test.go');
  const content='package '+path.basename(dir)+'\nimport ('+imports+')\nfunc TestOllaField(t *testing.T){'+code+'}\n';
  if(!fs.existsSync(file))fs.writeFileSync(file,content,{flag:'wx'});
  if(fs.readFileSync(file,'utf8')!==content)throw Error('test mismatch');
}
execFileSync('go',['test','-count=1',...Object.keys(tests).map(d=>'./'+d)],{cwd,stdio:'inherit',windowsHide:true});
