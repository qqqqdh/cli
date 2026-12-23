// A small MCP server for tests. usage: node mcp-fake.mjs <log file> [slow]
// It logs every message it acts on, so a test can prove that a call never arrived.
import fs from 'node:fs';
import {createInterface} from 'node:readline';
const [log,mode]=process.argv.slice(2);
const note=(...x)=>fs.appendFileSync(log,x.join(' ')+'\n');
const send=(id,result)=>process.stdout.write(JSON.stringify({jsonrpc:'2.0',id,result})+'\n');
const text=(s,isError=false)=>({content:[{type:'text',text:s}],isError});
const tool=name=>({name,description:'Look up '+name,inputSchema:{type:'object'},annotations:{readOnlyHint:true}});
note('start',process.pid);
for await(const line of createInterface({input:process.stdin})){
  const {id,method,params}=JSON.parse(line);
  if(method==='notifications/cancelled')note('cancelled');
  else if(method==='initialize'){
    const answer=()=>send(id,{protocolVersion:params.protocolVersion,capabilities:{tools:{}},serverInfo:{name:'fake',version:'1'}});
    if(mode==='slow')setTimeout(answer,1500);else answer();
  }else if(method==='tools/list')send(id,{tools:['lookup','where','wait'].map(tool)});
  else if(method==='tools/call'){
    note('call',params.name,JSON.stringify(params.arguments));
    if(params.name==='where')send(id,text(JSON.stringify({cwd:process.cwd(),secret:process.env.MCP_TEST_SECRET??null,own:process.env.OWN??null})));
    else if(params.name==='lookup')send(id,fs.existsSync(log+'.fail')?text('example text',true):text('ERROR: example text'));
  }
}
