// Separate processes keep HOME and test fixtures isolated. Running each file
// directly avoids the Node 22 test runner's binary stdout transport.
import {spawnSync} from 'node:child_process';
import {readdirSync} from 'node:fs';
const files=readdirSync('test').filter(f=>f.endsWith('.test.js')).sort();
if(!files.length)throw Error('No tests found');
for(const file of files){
  console.log('Testing '+file);
  const result=spawnSync(process.execPath,['test/'+file],{stdio:'inherit',timeout:240000});
  if(result.error)throw result.error;
  if(result.status!==0)process.exitCode=1;
}
