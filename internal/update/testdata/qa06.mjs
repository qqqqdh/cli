// Run explicitly with Node, npm and tar. This exercises the remaining JS
// installer in a disposable home. No project files or real releases are used.
import assert from 'node:assert/strict';
import child from 'node:child_process';
import {createHash, generateKeyPairSync, sign} from 'node:crypto';
import fs from 'node:fs';
import {syncBuiltinESMExports} from 'node:module';
import os from 'node:os';
import path from 'node:path';
import {pathToFileURL} from 'node:url';

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'ollacode-update-'));
const at = (...parts) => path.join(home, ...parts);
const write = (file, data) => fs.writeFileSync(file, typeof data === 'string' ? data : JSON.stringify(data));
const exec = child.execFileSync;
try {
  process.env.USERPROFILE = process.env.HOME = home;
  assert.equal(os.homedir(), home);
  const version = '2.0.23';
  const name = 'ollama-agent-cli-' + version + '.tgz';
  const url = 'https://github.com/qqqqdh/cli/releases/download/v' + version + '/' + name;
  const root = at('.ollacode', 'updates');
  for (const dir of [root, at('src'), at('package/bin'), at('package/src')]) fs.mkdirSync(dir, {recursive:true});
  for (const file of ['update.js', 'permissions.js', 'channel.js']) {
    fs.copyFileSync(new URL('../../../src/' + file, import.meta.url), at('src', file));
  }
  write(at('package.json'), {type:'module', version:'2.0.22'});
  write(at('package/package.json'), {name:'ollama-agent-cli', version});
  write(at('package/src/index.js'), '');
  write(at('package/bin/ollacode.js'), "console.log(process.argv[2] === '--version' ? '2.0.23' : 'duo-mcp')");
  exec('tar', ['-czf', name, 'package'], {cwd:home});
  const bytes = fs.readFileSync(at(name));
  const {publicKey, privateKey} = generateKeyPairSync('ed25519');
  write(at('key.pem'), publicKey.export({type:'spki',format:'pem'}));
  const digest = 'sha256:' + createHash('sha256').update(bytes).digest('hex');
  write(path.join(root, 'fixture.json'), {
    release:{tag_name:'v' + version, assets:[{name, browser_download_url:url, digest, size:bytes.length}]},
    signature:sign(null, bytes, privateKey).toString('base64')
  });

  // Keep the installer's actual env, argv, cwd and child processes. Preload
  // observations before application code, and stub only the network responses.
  const probe = new URL('./observe.mjs', import.meta.url).href;
  child.execFileSync = (bin, args, opts) => {
    assert.equal(bin, process.execPath);
    assert.equal(path.dirname(opts.cwd), root);
    assert.equal(opts.env.HOME, opts.cwd);
    assert.equal(opts.env.USERPROFILE, opts.cwd);
    if (args[1] === 'install') {
      write(path.join(opts.cwd, '.npmrc'), 'offline=true\ncache=./cache\nupdate-notifier=false\n');
    }
    return exec(bin, ['--import', probe, ...args], opts);
  };
  syncBuiltinESMExports();
  process.env.QA_FAKE_SECRET = 'fixture-only-marker';
  const {update} = await import(pathToFileURL(at('src/update.js')));
  update(['github', at('key.pem')]);
  assert.equal(update(['check']), '설치 완료 ' + version);
  const observations = fs.readFileSync(path.join(root, 'observations'), 'utf8').trim().split('\n');
  assert.deepEqual(observations, ['channel.js false', 'install false', '--version false', 'collab false']);
  assert.equal(update(['rollback']), '복원 완료 2.0.22 · 자동 업데이트 꺼짐');
  console.log('PASS · QA-06 · download, offline npm, --version, collab · no marker · JS rollback');
} finally {
  child.execFileSync = exec;
  syncBuiltinESMExports();
  fs.rmSync(home, {recursive:true, force:true});
}
