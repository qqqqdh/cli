// Loaded only by qa06.mjs in its temporary work directories.
import fs from 'node:fs';
import path from 'node:path';

const root = path.dirname(process.cwd());
const fixture = JSON.parse(fs.readFileSync(path.join(root, 'fixture.json'), 'utf8'));
const helper = path.basename(process.argv[1]) === 'channel.js';
const seen = 'QA_FAKE_SECRET' in process.env || Object.values(process.env).includes('fixture-only-marker');
fs.appendFileSync(path.join(root, 'observations'), (helper ? 'channel.js' : process.argv[2]) + ' ' + seen + '\n');
if (helper) {
  const asset = fixture.release.assets[0];
  globalThis.fetch = async url => {
    if (url === 'https://api.github.com/repos/qqqqdh/cli/releases/latest') return Response.json(fixture.release);
    if (url === asset.browser_download_url) return new Response(fs.readFileSync(path.resolve(root, '../..', asset.name)));
    if (url === asset.browser_download_url + '.sig') return new Response(fixture.signature);
    throw Error('unexpected download');
  };
}
