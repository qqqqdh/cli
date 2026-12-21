import { runCli } from './providers.js';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { stripVTControlCharacters } from 'node:util';

const roles = { claude: '설계와 요구사항', codex: '구현과 결함', antigravity: '테스트와 예외 처리' };
export async function trio(cwd, goal, signal, report, models = {}, run = runCli) {
  if (!goal?.trim()) throw Error('/trio plan|sprint 요청');
  const start=Date.now();
  let completed=0;
  const progress=()=> '['+(++completed)+'/3 · '+((Date.now()-start)/1000).toFixed(1)+'초] ';
  const results = await Promise.all(Object.entries(roles).map(async ([provider, role]) => {
    report(provider + ' · ' + role + ' 검토 중');
    try {
      const {text} = await run(provider, { cwd, signal, access: 'read', model: models[provider],
        prompt: 'Inspect relevant project files read-only. Never edit or delegate. Give concise advice in the user language (max 150 words). Focus: ' + role + '\nTask: ' + goal });
      const result = provider + ' · ' + role + '\n' + stripVTControlCharacters(text);
      report(progress()+result);
      return result;
    } catch (e) {
      signal.throwIfAborted();
      report(progress()+provider + ' 실패 · ' + stripVTControlCharacters(e.message));
      return null;
    }
  }));
  signal.throwIfAborted();
  if (results.includes(null)) throw Error('3인 검토 미완료 · 성공한 의견은 위에 표시했습니다. 구현은 시작하지 않았습니다.');
  return results.join('\n\n');
}

const exec = promisify(execFile);
export async function gitDiff(cwd, arg = '') {
  const staged = /^--staged(?:\s|$)/.test(arg);
  const file = arg.replace(/^--staged(?:\s|$)/,'').trim();
  const paths = file ? ['--', file] : ['--'];
  const git = async args => (await exec('git', ['--literal-pathspecs','-c','core.quotePath=false','--no-pager',...args],
    { cwd, windowsHide:true, maxBuffer: 8*1024*1024, timeout:20000 })).stdout;
  const diff = await git(['diff','--no-color','--no-ext-diff','--no-textconv',...(staged ? ['--cached'] : []),...paths]);
  const untracked = staged ? '' : await git(['ls-files','--others','--exclude-standard',...paths]);
  return [diff || '변경 없음', untracked && '미추적 파일\n' + untracked].filter(Boolean).join('\n');
}
