// QA보고서.md의 지적 사항을 재현합니다. 사용자 HOME과 프로젝트 폴더는 건드리지 않습니다.
// 사용법: node qa-repro/run-all.mjs [QA-ID ...]
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const all = ['QA-01', 'QA-02', 'QA-03', 'QA-04', 'QA-05', 'QA-06', 'QA-07', 'QA-08', 'QA-09', 'QA-10', 'QA-12'];
const ids = process.argv.length > 2 ? process.argv.slice(2) : all;
const results = [];
// 실제로 검사한 소스와 코어를 결과에 남깁니다. 코어가 없는 트리는 JS 기준판입니다.
const root = path.resolve(process.env.OLLACODE_TARGET ?? path.join(here, '..'));
const coreFile = path.join(root, 'bin', `ollacode-core-${process.platform}-${process.arch}${process.platform === 'win32' ? '.exe' : ''}`);
const target = { root, version: JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8')).version, core: null };
if (fs.existsSync(path.join(root, 'src', 'core.js'))) {
  const r = spawnSync(coreFile, ['-version'], { encoding: 'utf8' });
  target.core = { file: coreFile, version: r.stdout?.trim() || null, error: r.error?.message };
}
// 추측하지 않고 lib.mjs가 기록한 코어 호출로 경로를 정합니다. src를 직접 부르는 검사는 'js'입니다.
// 'go-판정'은 허용 여부만 코어가 정하고 실행은 JS가 맡는 도구(MCP 등)입니다.
const route = calls => !calls?.length ? 'js' : calls.every(c => c.includes(' external:')) ? 'go-판정' : 'go';
console.log(`대상 ${target.version} · ${root} · 코어 ${target.core?.version ?? '없음(JS)'}`);
for (const id of ids) {
  const base = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-qa-'));
  const home = path.join(base, 'home'), project = path.join(base, 'project');
  fs.mkdirSync(home); fs.mkdirSync(project);
  const env = { PATH:process.env.PATH,PATHEXT:process.env.PATHEXT,ComSpec:process.env.ComSpec,WINDIR:process.env.WINDIR,ProgramFiles:process.env.ProgramFiles,PSModulePath:process.env.PSModulePath, SystemRoot:process.env.SystemRoot, TEMP:process.env.TEMP, TMP:process.env.TMP, HOME:home, USERPROFILE:home, ...(process.env.OLLACODE_TARGET && { OLLACODE_TARGET: path.resolve(process.env.OLLACODE_TARGET) }) };
  const started = Date.now();
  const r = spawnSync(process.execPath, [path.join(here, 'cases.mjs'), id], { cwd: project, env, encoding: 'utf8', timeout: 120000 });
  const line = (r.stdout || '').trim().split('\n').reverse().find(l => l.startsWith('{"id"'));
  const parsed = line ? JSON.parse(line) : { id, reproduced: null, evidence: { error: (r.stderr || r.error?.message || '').slice(0, 400) } };
  parsed.ms = Date.now() - started;
  parsed.path = route(parsed.core);
  results.push(parsed);
  console.log(`${id}  ${parsed.reproduced === true ? '재현됨' : parsed.reproduced === false ? '재현 안 됨' : '실행 오류'}  [${parsed.path}]  (${parsed.ms} ms)`);
  for (const c of parsed.core ?? []) console.log('  코어 · ' + c);
  console.log('  ' + JSON.stringify(parsed.evidence));
  fs.rmSync(base, { recursive: true, force: true });
}
fs.writeFileSync(path.join(here, 'results.json'), JSON.stringify({ date: new Date().toISOString(), node: process.version, platform: process.platform, target, results }, null, 2));

if(results.some(x=>x.reproduced!==false))process.exitCode=1;
