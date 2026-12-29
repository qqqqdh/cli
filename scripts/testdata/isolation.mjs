// Observations from the Node-only container. The host checks these in Go.
import fs from 'node:fs';
import os from 'node:os';
let writeError = '';
try { fs.writeFileSync('/project/not-permitted', 'denied', {flag:'wx'}); }
catch (e) { writeError = e.code; }
console.log(JSON.stringify({
  uid: process.getuid(), cwd: process.cwd(), manifest: fs.existsSync('/project/package.json'),
  git: fs.existsSync('/project/.git'), writeError,
  internal: Object.values(os.networkInterfaces()).flat().map(n => n.internal)
}));
