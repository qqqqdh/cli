import fs from 'node:fs';
import path from 'node:path';
import { createHash } from 'node:crypto';

// Compare file content, including untracked files, without following symlinks.
// Coarse filesystem timestamps can hide equal-length writes in the same tick.
// Cache only stable files, never a digest captured near the last modification.
async function workspaceSnapshot(root, previous = new Map(), signal) {
  const files = new Map();
  const stableBefore = BigInt(Date.now() - 3000) * 1000000n;
  async function visit(directory, prefix) {
    for (const entry of await fs.promises.readdir(directory, { withFileTypes: true })) {
      signal?.throwIfAborted();
      if (entry.name === '.git' || entry.name === 'node_modules') continue;
      const relative = prefix + entry.name;
      if (relative === '.duo-session.json' || relative === '.duo-session.json.tmp') continue;
      const full = path.join(directory, entry.name);
      if (entry.isDirectory()) { await visit(full, relative + '/'); continue; }
      if (entry.isSymbolicLink()) {
        files.set(relative, { digest: 'link:' + await fs.promises.readlink(full) });
      } else if (entry.isFile()) {
        const stat = await fs.promises.stat(full, { bigint: true });
        const stamp = [stat.dev, stat.ino, stat.size, stat.mtimeNs, stat.ctimeNs, stat.mode].join(':');
        const cached = previous.get(relative);
        if (cached?.stable && cached.stamp === stamp) { files.set(relative, cached); continue; }
        const stable = stat.mtimeNs < stableBefore && stat.ctimeNs < stableBefore;
        const hash = createHash('sha256');
        for await (const chunk of fs.createReadStream(full, { signal })) hash.update(chunk);
        files.set(relative, { stamp, stable, digest: stat.mode + ':' + hash.digest('hex') });
      }
    }
  }
  await visit(root, '');
  return files;
}

function changedFiles(before, after) {
  return [...new Set([...before.keys(), ...after.keys()])].filter(p => before.get(p)?.digest !== after.get(p)?.digest);
}

export { workspaceSnapshot, changedFiles };
