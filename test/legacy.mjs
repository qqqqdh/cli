// Pre-cutover JS entry for agent compatibility tests only.
import {existsSync} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
const argv=process.argv.slice(2);
async function boot(){
  if(argv.length===1&&['-h','--help'].includes(argv[0])&&!existsSync(path.join(os.homedir(),'.ollacode','updates','state.json'))){
    const {USAGE}=await import('../src/help.js');
    return console.log(USAGE);
  }
  if(argv[0]==='queue-worker'){
    const {work}=await import('../src/queue.js');
    return work(process.cwd(),argv[1]);
  }
  const {update,source}=await import('../src/update.js');
  if(argv[0]==='update')return console.log(update(argv.slice(1)));
  const src=['service-worker','queue-worker'].includes(argv[0])?new URL('../src/',import.meta.url):source(argv.length===0&&process.stdin.isTTY);
  if(existsSync(new URL('help.js',src))&&argv.length===1&&['-h','--help','-v','--version'].includes(argv[0])){
    const {USAGE,installedVersion}=await import(new URL('help.js',src));
    return console.log(['-h','--help'].includes(argv[0])?USAGE:installedVersion());
  }
  const {main}=await import(new URL('index.js',src));
  return main(argv);
}
boot().catch((e) => {
  console.error(process.env.OLLACODE_DEBUG ? e?.stack ?? e : '✗ ' + (e?.message ?? e) + '\n  ollacode --help');
  process.exit(1);
});
