// Exercise the original Agent.run with fixed model replies and deterministic
// tool outcomes. Only the prompt, transport and execution boundary are mocked.
import path from 'node:path';
import {pathToFileURL} from 'node:url';
import {readFileSync} from 'node:fs';

const load = name => import(pathToFileURL(path.join(process.argv[2], 'src', name + '.js')));
const {Agent} = await load('agent');
const {DEFAULT_CONFIG} = await load('config');
const {tools, cases} = JSON.parse(readFileSync(0, 'utf8'));
const results = [];
for (const c of cases) {
  const a = new Agent({
    config:{...DEFAULT_CONFIG, maxTurns:c.limit, restricted:true, showStats:false, numCtx:16384, economy:false},
    skills:{list:()=>[]}, mcp:{servers:new Map(), resolve:()=>true},
    cwd:process.cwd(), onEvent:()=>{}
  });
  a.messages = [{role:'system',content:'system'}];
  a.liveUpdates = () => null;
  a.buildUserMessage = async content => ({role:'user',content});
  const handlers = new Map(tools.map(tool => [tool.name,{kind:tool.kind,tool}]));
  a.snapshot = {tools:{handlers,defs:[]}};
  const seen = [], calls = [];
  a.chat = async function*({messages}) {
    const reply = c.replies[Math.min(seen.length, c.replies.length - 1)];
    seen.push(structuredClone(messages));
    yield {done:true, message:reply};
  };
  a.executeTool = async (name,args) => {
    calls.push(name);
    return {text:'result',isError:args.path?.startsWith('bad') ?? false};
  };
  const result = await a.run('ask',new AbortController().signal);
  results.push({seen, calls, messages:a.messages, stopped:result?.stopped ?? ''});
}
process.stdout.write(JSON.stringify(results));
