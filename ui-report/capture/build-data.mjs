// capture.mjs가 만든 json 파일들을 viewer.html이 읽는 data.js로 묶습니다.
// 사용법: node build-data.mjs run.json fulldiff.json narrow.json ...
import fs from 'node:fs';
import path from 'node:path';

const runs = {};
for (const file of process.argv.slice(2)) runs[path.basename(file, '.json')] = JSON.parse(fs.readFileSync(file, 'utf8'));
fs.writeFileSync(path.join(path.dirname(new URL(import.meta.url).pathname.replace(/^\/(\w:)/, '$1')), 'data.js'), 'window.RUNS=' + JSON.stringify(runs) + ';');
console.log('data.js: ' + Object.keys(runs).join(', '));
