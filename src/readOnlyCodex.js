import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

const runFile = promisify(execFile);

// Codex's filesystem sandbox covers shell commands. External MCP tools run in
// their own processes, so keep them out of read-only design and review sessions.
async function readOnlyCodexArgs(command, prefix, cwd, signal) {
  const flags = ['--disable', 'apps', '--disable', 'plugins'];
  try {
    const { stdout } = await runFile(command, [...prefix, 'mcp', 'list', '--json', ...flags], {
      cwd, signal, timeout: 15000, windowsHide: true, maxBuffer: 4 * 1024 * 1024
    });
    for (const server of JSON.parse(stdout)) {
      if (server.enabled === false) continue;
      if (typeof server.name !== 'string' || !/^[a-zA-Z0-9_-]+$/.test(server.name)) throw new Error('Invalid MCP server name');
      flags.push('-c', 'mcp_servers.' + server.name + '.enabled=false');
    }
    return flags;
  } catch {
    signal?.throwIfAborted();
    throw new Error('Codex 읽기 전용 설정을 확인할 수 없습니다. codex mcp list --json 실행 상태를 확인하세요.');
  }
}

export { readOnlyCodexArgs };
